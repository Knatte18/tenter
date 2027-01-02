//! Finds the files that an agent must not change, but could change by another name, a so-called hard link,
//! and tells those that someone wants kept from those that a tool or git has shared between folders.
//! It also finds the files that an agent can change and that have a name outside what the tent opens.

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs::{self, DirEntry, Metadata};
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirEntryExt, MetadataExt};

use super::levels::{Decisions, Level};
use super::lines::{Gathered, Rule};
use super::look_up::{as_path, is_own, join, name_of, parent};
use super::making::{Refused, refuse_at};
use super::second_names::{
    FileNumber, Name, UNREAD_FAULT, Walk, is_git_object_file, may_be_at_two_paths, name_at,
    number_of,
};
use crate::finished::Kind;

/// A file that the tent can change by at least one name.
#[derive(Default)]
struct WritableFile {
    /// The paths by which the tent can change the file.
    writable: BTreeSet<Vec<u8>>,
    /// The paths by which the tent can only read the file.
    read_only: BTreeSet<Vec<u8>>,
    /// The names seen so far. A folder that is mounted in two places gives two paths for one name.
    names: HashSet<Name>,
    /// How many names the file has.
    count: u64,
}

impl WritableFile {
    /// Reports whether the file has a name that was not seen.
    fn lacks_name(&self) -> bool {
        (self.names.len() as u64) < self.count
    }

    /// Reports whether the names tell that a tool or git made them, and not someone who wants the file kept:
    /// git names its object files so, the store of a package manager has a name that the tent does not open,
    /// and a package has the same place in each folder that it is installed in.
    fn is_shared_by_tool(&self) -> bool {
        let mut paths = self.writable.iter().chain(&self.read_only);
        self.lacks_name()
            || paths.any(|path| is_git_object_file(path))
            || self.has_same_place_twice()
    }

    /// Reports whether the file has one name, in folders of one name, both where it can be changed and where it cannot.
    fn has_same_place_twice(&self) -> bool {
        let place = |path: &[u8]| (name_of(parent(path)).to_vec(), name_of(path).to_vec());
        let places: HashSet<_> = self.writable.iter().map(|path| place(path)).collect();
        let mut read_only = self.read_only.iter();
        read_only.any(|path| places.contains(&place(path)))
    }
}

impl Gathered<'_> {
    /// Returns the paths that a rule opens only for reading and that no `*` and no bare name matched.
    pub fn paths_named_for_reading(&self) -> BTreeSet<Vec<u8>> {
        let is_named = |rule: &Rule| rule.level == Level::Read && !rule.is_starred;
        let named = self
            .rules
            .iter()
            .filter(|(_, rules)| rules.iter().any(is_named));
        named.map(|(path, _)| path.clone()).collect()
    }

    /// Refuses a file that `decided` opens only for reading when it can be changed by another name.
    /// Files that a tool or git shares between folders are let through,
    /// but never one with a path in `named_for_reading`.
    /// The user is warned in one line of those let through,
    /// and of each file that can be changed and has a name that `decided` does not open.
    pub fn check_read_only_files(
        &mut self,
        decided: &Decisions,
        named_for_reading: &BTreeSet<Vec<u8>>,
    ) -> Result<(), Refused> {
        let mut files = self.writable_files(decided)?;
        // A mount can show a file at a second path, which then counts as a name and hides one that is only read.
        if !may_be_at_two_paths() {
            files.retain(|_, file| file.lacks_name());
        }
        if files.is_empty() {
            return Ok(());
        }
        self.add_read_only_names(decided, &mut files)?;
        // The files are gone through in order, so that the same one is named each time.
        let by_name: BTreeMap<&Vec<u8>, (&WritableFile, &Vec<u8>)> = files
            .values()
            .filter_map(|file| Some((file.read_only.first()?, (file, file.writable.first()?))))
            .collect();
        for (&kept, &(file, writable)) in &by_name {
            let mut read_only = file.read_only.iter();
            let named = read_only.find(|&path| named_for_reading.contains(path));
            if named.is_none() && (file.is_shared_by_tool() || self.lies_in_cache(decided, file)) {
                continue;
            }
            let reason: [&[u8]; 4] = [
                named.unwrap_or(kept),
                b" is open only for reading, but the same file can be changed as ",
                writable,
                b": remove that name, or put a copy in its place",
            ];
            let around = decided
                .nearest(writable)
                .expect("a path that the tent can change lies in something decided");
            return Err(refuse_at(&around.from, reason.concat()));
        }
        let lacking_name = files.values().filter(|file| file.lacks_name());
        let named_elsewhere: BTreeSet<&Vec<u8>> = lacking_name
            .filter_map(|file| file.writable.first())
            .collect();
        let shared = [
            by_name
                .first_key_value()
                .map(|(kept, (_, writable))| read_only_files(by_name.len(), kept, writable)),
            named_elsewhere
                .first()
                .map(|path| files_named_elsewhere(named_elsewhere.len(), path)),
        ];
        let shared: Vec<Vec<u8>> = shared.into_iter().flatten().collect();
        if !shared.is_empty() {
            self.warn(shared_files(&shared));
        }
        Ok(())
    }

    /// Returns the files with more than one name that the tent can change.
    fn writable_files(
        &self,
        decided: &Decisions,
    ) -> Result<HashMap<FileNumber, WritableFile>, Refused> {
        let mut files: HashMap<FileNumber, WritableFile> = HashMap::new();
        let mut walk = Walk::new(roots(decided, |kind| kind == Kind::Write), false);
        while !walk.is_over() {
            if let Some((path, about)) = self.step(decided, &mut walk) {
                let file = files.entry(number_of(&about)).or_default();
                file.count = about.nlink();
                file.names.extend(name_at(&path));
                file.writable.insert(path);
            }
        }
        walk.check()?;
        Ok(files)
    }

    /// Adds the names that the files have where the tent can read and not change them.
    /// A folder of another user's that the policy does not open is not gone into.
    fn add_read_only_names(
        &self,
        decided: &Decisions,
        files: &mut HashMap<FileNumber, WritableFile>,
    ) -> Result<(), Refused> {
        // The number comes with the name, so only what may be one of the files is looked at itself.
        let numbers: HashSet<u64> = files.keys().map(|&(_, number)| number).collect();
        let mut add = |path: Vec<u8>, about: &Metadata| {
            if let Some(file) = files.get_mut(&number_of(about)) {
                file.names.extend(name_at(&path));
                file.read_only.insert(path);
            }
        };
        let is_read_only = |kind| matches!(kind, Kind::Read | Kind::Sockets | Kind::Locked);
        let mut folders = Vec::new();
        for root in roots(decided, is_read_only) {
            match self.metadata_of(&root)? {
                Some(about) if about.is_dir() => {
                    // A system folder that only a pack opens is large, and is left out to keep the start short.
                    if is_own(&root) || self.is_opened_by_policy(&root) {
                        folders.push(root);
                    }
                }
                Some(about) => add(root, &about),
                None => {}
            }
        }
        while let Some(folder) = folders.pop() {
            let entries = entries_of(&folder)
                .map_err(|error| self.refuse_unread(UNREAD_FAULT, &folder, &error))?;
            for entry in entries {
                let path = join(&folder, entry.file_name().as_bytes());
                if decided.of(&path).is_some() {
                    continue;
                }
                if entry.file_type().is_ok_and(|kind| kind.is_dir()) {
                    folders.push(path);
                } else if numbers.contains(&entry.ino())
                    && let Some(about) = self.metadata_of(&path)?
                {
                    add(path, &about);
                }
            }
        }
        Ok(())
    }

    /// Reports whether the tent can change the file by a path in a folder that is open as a cache.
    fn lies_in_cache(&self, decided: &Decisions, file: &WritableFile) -> bool {
        file.writable.iter().any(|path| {
            // A rule for the file itself has the level of a cache too, when it is a lock file.
            let around = decided.nearest(path).filter(|around| around.path != *path);
            let rules = around.and_then(|around| self.rules.get(&around.path));
            // A line under write for the same folder wins over the cache, which stays a cache all the same.
            rules.is_some_and(|rules| rules.iter().any(|rule| rule.level == Level::Cache))
        })
    }
}

/// Returns the paths whose decision is of a kind that `is_wanted` takes.
fn roots(decided: &Decisions, is_wanted: impl Fn(Kind) -> bool) -> Vec<Vec<u8>> {
    let wanted = decided
        .iter()
        .filter(|(_, decision)| is_wanted(decision.kind));
    wanted.map(|(root, _)| root.to_vec()).collect()
}

/// Returns what lies in the folder, and nothing for one that is gone or that another user closes to this one.
fn entries_of(folder: &[u8]) -> io::Result<Vec<DirEntry>> {
    match fs::read_dir(as_path(folder)).and_then(Iterator::collect) {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(Vec::new()),
        Err(error) if error.kind() == ErrorKind::PermissionDenied && !is_own(folder) => {
            Ok(Vec::new())
        }
        entries => entries,
    }
}

/// Returns the words for `count` files that are open only for reading, of which one has the two names given.
fn read_only_files(count: usize, kept: &[u8], writable: &[u8]) -> Vec<u8> {
    let files = if count == 1 { "file" } else { "files" };
    let start = format!("{count} {files} open only for reading, such as ");
    [start.as_bytes(), kept, b" by its second name ", writable].concat()
}

/// Returns the words for `count` files that have a name the tent does not open, of which one lies at the path.
fn files_named_elsewhere(count: usize, path: &[u8]) -> Vec<u8> {
    let files = if count == 1 {
        "file that also has a name"
    } else {
        "files that also have a name"
    };
    let start = format!("{count} {files} outside what this tent opens, such as ");
    [start.as_bytes(), path].concat()
}

/// Returns the warning about the files that the words in `shared` tell of.
fn shared_files(shared: &[Vec<u8>]) -> Vec<u8> {
    let parts: [&[u8]; 3] = [
        b"an agent can change ",
        &shared.join(b", and ".as_slice()),
        b": a tool or git seems to share files this way, so a change can reach other projects and installed tools, \
          and a file with a copy in its place is safe",
    ];
    parts.concat()
}
