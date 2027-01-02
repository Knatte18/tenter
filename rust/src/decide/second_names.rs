//! Finds the closed and locked files that an agent could reach by another name, a so-called hard link.

use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::fs::{self, Metadata};
use std::io::ErrorKind;
use std::os::unix::fs::MetadataExt;

use super::levels::{Decisions, Level};
use super::lines::{Gathered, Source};
use super::look_up::{as_path, is_out_of_reach, join, parent, read_folder, with_links};
use super::making::{Refused, refuse_at};
use crate::finished::Kind;
use crate::repositories::is_git_folder;

/// What one file is told from every other on the machine by, whatever names it has: its device and its number.
type FileNumber = (u64, u64);

/// A closed or locked file that has more than one name.
struct GuardedFile {
    /// A name by which the file is closed, and the line that closes it, when there is such a name.
    closed: Option<(Vec<u8>, Source)>,
    /// A name by which the file is locked, when there is one.
    locked: Option<Vec<u8>>,
    /// The names seen so far.
    names: BTreeSet<Vec<u8>>,
    /// How many names the file has.
    count: u64,
}

type GuardedFiles = HashMap<FileNumber, GuardedFile>;

/// What would be decided about a path.
struct Guard<'a> {
    path: &'a [u8],
    kind: Kind,
    from: &'a Source,
}

impl Gathered<'_> {
    /// Refuses a closed file that `decided` opens by another name,
    /// and a locked one that can be written by another name.
    pub fn check_second_names(&self, decided: &Decisions) -> Result<(), Refused> {
        let mut guarded = GuardedFiles::new();
        for (root, decision) in decided.iter() {
            let guard = if decision.kind == Kind::PutIn {
                self.decision_under(decided, root)
            } else {
                Some(Guard {
                    path: root,
                    kind: decision.kind,
                    from: &decision.from,
                })
            };
            let Some(guard) = guard else {
                continue;
            };
            let is_closed = matches!(guard.kind, Kind::ClosedFolder | Kind::ClosedFile);
            // A git folder outside the open folders is only read, but its files must not be changed either.
            let is_outside = self.search.outside.contains(guard.path);
            if !is_closed && guard.kind != Kind::Locked && !is_outside {
                continue;
            }
            self.visit_files(decided, root, true, |path, about| {
                if about.nlink() < 2 {
                    return;
                }
                let file = guarded
                    .entry((about.dev(), about.ino()))
                    .or_insert_with(|| GuardedFile {
                        closed: None,
                        locked: None,
                        names: BTreeSet::new(),
                        count: about.nlink(),
                    });
                file.names.insert(path.to_vec());
                if is_closed {
                    file.closed = Some((path.to_vec(), guard.from.clone()));
                } else {
                    file.locked = Some(path.to_vec());
                }
            })?;
        }
        self.find_missing_names(decided, &mut guarded)?;
        refuse_second_names(decided, &guarded)
    }

    /// Goes through all that is open when a guarded file has more names than those seen.
    fn find_missing_names(
        &self,
        decided: &Decisions,
        guarded: &mut GuardedFiles,
    ) -> Result<(), Refused> {
        let is_missing = |file: &GuardedFile| (file.names.len() as u64) < file.count;
        if !guarded.values().any(is_missing) {
            return Ok(());
        }
        for (root, decision) in decided.iter() {
            if !decision.kind.is_readable() {
                continue;
            }
            self.visit_files(decided, root, false, |path, about| {
                if let Some(file) = guarded.get_mut(&(about.dev(), about.ino())) {
                    file.names.insert(path.to_vec());
                }
            })?;
        }
        Ok(())
    }

    /// Calls `visit` for each file that `root` decides for, which is `root` itself when that is a file.
    /// It leaves out links, and git's object files when `without_objects` is true.
    fn visit_files(
        &self,
        decided: &Decisions,
        root: &[u8],
        without_objects: bool,
        mut visit: impl FnMut(&[u8], &Metadata),
    ) -> Result<(), Refused> {
        const FAULT: &[u8] =
            b"tenter cannot look whether a closed or locked file has a second name that is open: ";
        // A program in a tent can make folders so deep that a call for each level would use up the stack.
        let mut waiting = vec![root.to_vec()];
        while let Some(path) = waiting.pop() {
            let about = match fs::symlink_metadata(as_path(&path)) {
                Ok(about) => about,
                Err(error) => {
                    let error = with_links(error, &path, &[]);
                    if error.kind() == ErrorKind::NotFound || is_out_of_reach(&error) {
                        continue;
                    }
                    return Err(self.refuse_unread(FAULT, &path, &error));
                }
            };
            if !about.is_dir() {
                let is_left_out = about.is_symlink()
                    || without_objects && about.nlink() > 1 && is_git_object_file(&path);
                if !is_left_out {
                    visit(&path, &about);
                }
                continue;
            }
            let entries =
                read_folder(&path).map_err(|error| self.refuse_unread(FAULT, &path, &error))?;
            // The last path is taken first.
            let inside = entries
                .into_iter()
                .rev()
                .map(|(name, _)| join(&path, &name));
            waiting.extend(inside.filter(|inside| decided.of(inside).is_none()));
        }
        Ok(())
    }

    /// Returns what would be decided about the file outside at the path, where a file is put in.
    fn decision_under<'a>(&'a self, decided: &'a Decisions, path: &'a [u8]) -> Option<Guard<'a>> {
        let rules = self.rules.get(path).into_iter().flatten();
        let others = rules.filter(|rule| rule.level != Level::PutIn);
        let Some(wins) = others.rev().max_by_key(|rule| rule.level) else {
            let around = decided.nearest(parent(path))?;
            return Some(Guard {
                path: &around.path,
                kind: around.kind,
                from: &around.from,
            });
        };
        let kind = match wins.level {
            Level::Closed => Kind::ClosedFile,
            Level::Locked => Kind::Locked,
            _ => Kind::Read,
        };
        Some(Guard {
            path,
            kind,
            from: &wins.from,
        })
    }
}

/// Refuses the names that let an agent past what `decided` closes or locks.
fn refuse_second_names(decided: &Decisions, guarded: &GuardedFiles) -> Result<(), Refused> {
    // The names are gone through in order, so that the same fault is named each time.
    let by_name: BTreeMap<&Vec<u8>, &GuardedFile> = guarded
        .values()
        .flat_map(|file| file.names.iter().map(move |name| (name, file)))
        .collect();
    for (name, file) in by_name {
        // The tent holds a file put in there, and not the file with this name.
        let around = decided.nearest(name);
        let Some(around) = around.filter(|around| around.kind != Kind::PutIn) else {
            continue;
        };
        if let Some((closed, from)) = &file.closed
            && around.kind.is_readable()
        {
            let reason: [&[u8]; 4] = [
                closed,
                b" is closed, but the same file can be read as ",
                name,
                b": remove that name, or close it too",
            ];
            return Err(refuse_at(from, reason.concat()));
        }
        if let Some(locked) = &file.locked
            && around.kind == Kind::Write
        {
            let reason: [&[u8]; 4] = [
                locked,
                b" is locked, but the same file can be changed as ",
                name,
                b": remove that name",
            ];
            return Err(refuse_at(&around.from, reason.concat()));
        }
    }
    Ok(())
}

/// Reports whether the path is a file of a git folder's objects, under a name that git gives such a file
/// in an objects folder, which a local clone shares. Those of files that git was stopped from finishing
/// count too. The name `info/alternates` is none of them.
fn is_git_object_file(path: &[u8]) -> bool {
    const OBJECTS: &[u8] = b"/objects/";
    let holder = (0..path.len())
        .rev()
        .find(|&at| path[at..].strip_prefix(OBJECTS).is_some_and(is_object_name));
    holder.is_some_and(|at| is_git_folder(as_path(&path[..at])))
}

/// Reports whether what follows an objects folder is such a name, also in a folder for what is coming in.
fn is_object_name(rest: &[u8]) -> bool {
    let is_incoming = rest.starts_with(b"incoming-") || rest.starts_with(b"tmp_objdir-");
    let in_incoming = is_incoming
        .then(|| rest.splitn(2, |&byte| byte == b'/').nth(1))
        .flatten();
    is_name_in_objects(rest) || in_incoming.is_some_and(is_name_in_objects)
}

/// Reports whether the path in an objects folder is one that git gives a file.
fn is_name_in_objects(path: &[u8]) -> bool {
    let is_hex = |text: &[u8], length: usize| {
        text.len() == length
            && text
                .iter()
                .all(|byte| matches!(byte, b'0'..=b'9' | b'a'..=b'f'))
    };
    let is_unfinished = |name: &[u8]| name.starts_with(b"tmp_obj_");
    let parts: Vec<&[u8]> = path.split(|&byte| byte == b'/').collect();
    match parts.as_slice() {
        [b"pack", name, ..] => {
            let starts: [&[u8]; 4] = [b"pack-", b"multi-pack-index", b"tmp_", b".tmp-"];
            starts.iter().any(|start| name.starts_with(start))
        }
        [b"info", b"packs" | b"commit-graph"] | [b"info", b"commit-graphs", _] => true,
        [name] => is_unfinished(name),
        [folder, name] => {
            is_hex(folder, 2) && (is_unfinished(name) || is_hex(name, 38) || is_hex(name, 62))
        }
        _ => false,
    }
}
