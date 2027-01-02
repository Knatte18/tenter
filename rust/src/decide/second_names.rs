//! Finds the closed and locked files that an agent could reach by another name, a so-called hard link.

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs::{self, Metadata};
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirEntryExt, MetadataExt};

use super::levels::{Decisions, Level};
use super::lines::{Gathered, Source};
use super::look_up::{as_path, is_out_of_reach, join, name_of, parent, read_folder, with_links};
use super::making::{Refused, refuse_at};
use crate::finished::Kind;
use crate::mount_list;
use crate::repositories::is_git_folder;

/// How a refusal over a path that cannot be looked at begins.
pub const UNREAD_FAULT: &[u8] =
    b"tenter cannot look whether a file that is closed or must not be changed has a second name that is open: ";

/// What one file is told from every other on the machine by, whatever names it has: its device and its number.
pub type FileNumber = (u64, u64);

/// What one name of a file is told from every other by: the folder that holds it, and the name there.
pub type Name = (FileNumber, Vec<u8>);

/// A file that has more than one name.
#[derive(Default)]
struct NamedFile {
    /// A name by which the file is closed, and the line that closes it, when there is such a name.
    closed: Option<(Vec<u8>, Source)>,
    /// A name by which the file is locked, when there is one.
    locked: Option<Vec<u8>>,
    /// Whether the tent can read the file by one of the names.
    is_open: bool,
    /// The paths seen so far.
    paths: BTreeSet<Vec<u8>>,
    /// The names seen so far. A folder that is mounted in two places gives two paths for one name.
    names: HashSet<Name>,
    /// How many names the file has.
    count: u64,
}

impl NamedFile {
    /// Reports whether the file has a name that was not seen.
    fn lacks_name(&self) -> bool {
        (self.names.len() as u64) < self.count
    }

    /// Reports whether the file is closed or locked by one of the names seen.
    fn is_guarded(&self) -> bool {
        self.closed.is_some() || self.locked.is_some()
    }
}

/// What the tent does with the file at a path.
enum Reach<'a> {
    Open,
    Locked,
    Closed(&'a Source),
    /// The path is not in the tent, or is known to be open.
    Harmless,
}

/// The files with more than one name that were seen.
#[derive(Default)]
struct NamedFiles(HashMap<FileNumber, NamedFile>);

impl NamedFiles {
    /// Adds the path as a name of the file that it leads to.
    fn add(&mut self, path: Vec<u8>, about: &Metadata, reach: &Reach) {
        let file = self.0.entry(number_of(about)).or_default();
        file.count = about.nlink();
        match reach {
            Reach::Open => file.is_open = true,
            Reach::Locked => file.locked = Some(path.clone()),
            Reach::Closed(from) => file.closed = Some((path.clone(), (*from).clone())),
            Reach::Harmless => {}
        }
        file.names.extend(name_at(&path));
        file.paths.insert(path);
    }

    /// Reports whether a file is closed or locked by one of the names seen.
    fn has_guarded(&self) -> bool {
        self.0.values().any(NamedFile::is_guarded)
    }

    /// Reports whether a file that is closed or locked has a name that was not seen.
    fn has_guarded_lacking_name(&self) -> bool {
        let mut files = self.0.values();
        files.any(|file| file.is_guarded() && file.lacks_name())
    }

    /// Reports whether a file that the tent can read has a name that was not seen.
    fn has_open_lacking_name(&self) -> bool {
        self.open_lacking_name().next().is_some()
    }

    /// Returns each file that the tent can read and that has a name that was not seen.
    fn open_lacking_name(&self) -> impl Iterator<Item = (&FileNumber, &NamedFile)> {
        let files = self.0.iter();
        files.filter(|(_, file)| file.is_open && file.lacks_name())
    }
}

/// A way through folders that can be gone one path at a time.
pub struct Walk {
    /// The paths that are left. The last one is taken first.
    waiting: Vec<Vec<u8>>,
    /// Whether git's object files are left out.
    without_objects: bool,
    /// How many folders were read.
    folders: usize,
    /// Why the walk ended before all was seen, when it did.
    fault: Option<Refused>,
}

impl Walk {
    /// Returns a walk through the paths and all that lies in them.
    pub fn new(waiting: Vec<Vec<u8>>, without_objects: bool) -> Self {
        Self {
            waiting,
            without_objects,
            folders: 0,
            fault: None,
        }
    }

    /// Takes steps until a folder was read, or several other paths were looked at, which costs about as much.
    fn take_turn(&mut self, mut step: impl FnMut(&mut Self)) {
        const MOST_STEPS: usize = 16;
        let before = self.folders;
        for _ in 0..MOST_STEPS {
            step(self);
            if self.folders > before {
                break;
            }
        }
    }

    /// Reports whether nothing is left to look at, also when a fault ended the walk.
    pub fn is_over(&self) -> bool {
        self.waiting.is_empty()
    }

    /// Reports whether all was seen.
    fn has_seen_all(&self) -> bool {
        self.is_over() && self.fault.is_none()
    }

    /// Returns the fault that ended the walk, when one did.
    pub fn check(self) -> Result<(), Refused> {
        self.fault.map_or(Ok(()), Err)
    }
}

/// What lies at a path.
enum Seen {
    /// Nothing, a link, or what no tent can open.
    Nothing,
    File(Metadata),
    /// The paths in the folder that have no decision of their own.
    Folder(Vec<Vec<u8>>),
}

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
        let mut files = NamedFiles::default();
        self.add_guarded_files(decided, &mut files)?;
        let mut closed = self.walk_of_closed_folders(decided)?;
        let readable = decided
            .iter()
            .filter(|(_, decision)| decision.kind.is_readable());
        let mut open = Walk::new(readable.map(|(root, _)| root.to_vec()).collect(), false);

        // Each walk alone can show that no file in a closed folder is open, and either can be by far the longer one.
        while !closed.is_over() && !open.is_over() {
            closed.take_turn(|walk| self.step_in_closed(decided, walk, &mut files));
            open.take_turn(|walk| self.step_in_open(decided, walk, &mut files));
        }
        if !closed.has_seen_all() {
            while !open.is_over() {
                self.step_in_open(decided, &mut open, &mut files);
            }
            if open.has_seen_all() {
                add_names_beside(decided, &mut files);
            }
            // A mount can show a file at a second path, which then counts as a name and hides a closed one.
            if !open.has_seen_all() || files.has_open_lacking_name() || may_be_at_two_paths() {
                while !closed.is_over() {
                    self.step_in_closed(decided, &mut closed, &mut files);
                }
                closed.check()?;
            }
        }
        // A mount can also count as a name of a closed or locked file and hide one that is open.
        if files.has_guarded_lacking_name() || files.has_guarded() && may_be_at_two_paths() {
            while !open.is_over() {
                self.step_in_open(decided, &mut open, &mut files);
            }
            open.check()?;
        }
        refuse_second_names(decided, &files)
    }

    /// Adds the files with more than one name that are closed or locked, but for those in closed folders.
    fn add_guarded_files(
        &self,
        decided: &Decisions,
        files: &mut NamedFiles,
    ) -> Result<(), Refused> {
        for (root, decision) in decided.iter() {
            if decision.kind == Kind::ClosedFolder {
                continue;
            }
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
            let reach = if is_closed {
                Reach::Closed(guard.from)
            } else {
                Reach::Locked
            };
            let mut walk = Walk::new(vec![root.to_vec()], true);
            while !walk.is_over() {
                if let Some((path, about)) = self.step(decided, &mut walk) {
                    files.add(path, &about, &reach);
                }
            }
            walk.check()?;
        }
        Ok(())
    }

    /// Returns a walk through all closed folders.
    /// It refuses one that cannot be read or searched, also when the walk is never gone.
    fn walk_of_closed_folders(&self, decided: &Decisions) -> Result<Walk, Refused> {
        let mut roots = Vec::new();
        for (root, decision) in decided.iter() {
            if decision.kind != Kind::ClosedFolder {
                continue;
            }
            if let Seen::Folder(inside) = self.look_into(decided, root)?
                && let Some(first) = inside.first()
            {
                self.metadata_of(first)?;
            }
            roots.push(root.to_vec());
        }
        Ok(Walk::new(roots, true))
    }

    /// Takes one step in the walk through the closed folders, and adds the file there.
    fn step_in_closed(&self, decided: &Decisions, walk: &mut Walk, files: &mut NamedFiles) {
        if let Some((path, about)) = self.step(decided, walk)
            && let Some(around) = decided.nearest(&path)
        {
            files.add(path, &about, &Reach::Closed(&around.from));
        }
    }

    /// Takes one step in the walk through what is open, and adds the file there.
    fn step_in_open(&self, decided: &Decisions, walk: &mut Walk, files: &mut NamedFiles) {
        if let Some((path, about)) = self.step(decided, walk) {
            files.add(path, &about, &Reach::Open);
        }
    }

    /// Looks at the next path of the walk, and returns it when it is a file with more than one name.
    pub fn step(&self, decided: &Decisions, walk: &mut Walk) -> Option<(Vec<u8>, Metadata)> {
        let path = walk.waiting.pop()?;
        match self.look_into(decided, &path) {
            Ok(Seen::Folder(inside)) => {
                walk.folders += 1;
                walk.waiting.extend(inside.into_iter().rev());
            }
            Ok(Seen::File(about)) => {
                let is_left_out =
                    about.nlink() < 2 || walk.without_objects && is_git_object_file(&path);
                return (!is_left_out).then_some((path, about));
            }
            Ok(Seen::Nothing) => {}
            Err(fault) => {
                walk.waiting.clear();
                walk.fault = Some(fault);
            }
        }
        None
    }

    /// Returns what lies at the path.
    fn look_into(&self, decided: &Decisions, path: &[u8]) -> Result<Seen, Refused> {
        let about = match self.metadata_of(path)? {
            Some(about) if !about.is_symlink() => about,
            _ => return Ok(Seen::Nothing),
        };
        if !about.is_dir() {
            return Ok(Seen::File(about));
        }
        let entries =
            read_folder(path).map_err(|error| self.refuse_unread(UNREAD_FAULT, path, &error))?;
        let inside = entries.into_iter().map(|(name, _)| join(path, &name));
        let undecided = inside.filter(|inside| decided.of(inside).is_none());
        Ok(Seen::Folder(undecided.collect()))
    }

    /// Returns what the system says about the path itself,
    /// and nothing when it is gone or a folder of another user's closes it.
    pub fn metadata_of(&self, path: &[u8]) -> Result<Option<Metadata>, Refused> {
        match fs::symlink_metadata(as_path(path)) {
            Ok(about) => Ok(Some(about)),
            Err(error) => {
                let error = with_links(error, path, &[]);
                if error.kind() == ErrorKind::NotFound || is_out_of_reach(&error) {
                    return Ok(None);
                }
                Err(self.refuse_unread(UNREAD_FAULT, path, &error))
            }
        }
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

/// Reports whether the mounts may show one file or folder of the machine at two paths,
/// also when they cannot be read.
pub fn may_be_at_two_paths() -> bool {
    fs::read("/proc/self/mountinfo").map_or(true, |list| mount_list::may_show_twice(&list))
}

/// Adds the names that lie right in a folder around something open, and that no line closes,
/// for each open file that has a name that was not seen.
fn add_names_beside(decided: &Decisions, files: &mut NamedFiles) {
    let wanted: HashSet<FileNumber> = files
        .open_lacking_name()
        .map(|(number, _)| *number)
        .collect();
    if wanted.is_empty() {
        return;
    }
    // Most such files are programs of the system, whose other names lie among the programs.
    let roots = decided
        .iter()
        .filter(|(_, decision)| decision.kind.is_readable());
    let seen = files.open_lacking_name().flat_map(|(_, file)| &file.paths);
    let folders: BTreeSet<Vec<u8>> = roots
        .map(|(root, _)| root)
        .chain(seen.map(Vec::as_slice))
        .map(|path| parent(path).to_vec())
        .collect();
    let numbers: HashSet<u64> = wanted.iter().map(|&(_, number)| number).collect();
    for folder in folders {
        // A name that is not found here is looked for in the closed folders.
        let Ok(entries) = fs::read_dir(as_path(&folder)) else {
            continue;
        };
        for entry in entries.flatten() {
            if !numbers.contains(&entry.ino()) {
                continue;
            }
            let path = join(&folder, entry.file_name().as_bytes());
            let around = decided.nearest(&path);
            let is_harmless = around.is_none_or(|around| around.kind.is_readable());
            if let Ok(about) = fs::symlink_metadata(as_path(&path))
                && is_harmless
                && wanted.contains(&number_of(&about))
            {
                files.add(path, &about, &Reach::Harmless);
            }
        }
    }
}

/// Refuses the names that let an agent past what `decided` closes or locks.
fn refuse_second_names(decided: &Decisions, files: &NamedFiles) -> Result<(), Refused> {
    // The names are gone through in order, so that the same fault is named each time.
    let guarded = files.0.values().filter(|file| file.is_guarded());
    let by_name: BTreeMap<&Vec<u8>, &NamedFile> = guarded
        .flat_map(|file| file.paths.iter().map(move |path| (path, file)))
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

/// Returns what the file or folder is told from every other by.
pub fn number_of(about: &Metadata) -> FileNumber {
    (about.dev(), about.ino())
}

/// Returns the name at the path, and nothing when the folder that held it is gone.
pub fn name_at(path: &[u8]) -> Option<Name> {
    let holder = fs::symlink_metadata(as_path(parent(path))).ok()?;
    Some((number_of(&holder), name_of(path).to_vec()))
}

/// Reports whether the path is a file of a git folder's objects, under a name that git gives such a file
/// in an objects folder, which a local clone shares. Those of files that git was stopped from finishing
/// count too. The name `info/alternates` is none of them.
pub fn is_git_object_file(path: &[u8]) -> bool {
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
