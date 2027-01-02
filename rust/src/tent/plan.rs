//! Turns a list into the arguments and the open files that `bwrap` makes the tent from.

use std::os::fd::{AsRawFd, OwnedFd};

use super::ground::Ground;
use super::open;
use crate::doors::git_door::shim;
use crate::doors::outside_door::caller;
use crate::escape::readable;
use crate::filter::Made;
use crate::list::{FullPath, List};
use crate::places::{self, Checks};
use crate::refusal::Refusal;
use crate::{filter, limit, rooms, stay};

/// Where this program's own file lies in the tent.
pub const OWN_FILE: &str = "/run/tenter/tenter";

/// The folder in the tent of a program that stands in its `PATH` so that `tenter` is found. It holds nothing else.
pub const SEARCHED_FOLDER: &str = "/run/tenter/bin";

/// What `tenter` is found as there, which leads to the program's own file.
const SEARCHED_LINK: &str = "/run/tenter/bin/tenter";

/// The number of arguments that is too many for `bwrap`.
const MOST_ARGUMENTS: usize = 9000;

/// How many arguments `bwrap` gets beside those of the plan: its own name, where to read the plan, and what to start.
const ARGUMENTS_BESIDE: usize = 8;

/// More open files than `bwrap` and the first program need for themselves.
const SPARE_FILES: u64 = 64;

/// Arguments of `bwrap`, which follows them in their order, the open files that they name by number, and what the
/// check of the mounts needs.
pub struct Plan {
    arguments: Vec<Vec<u8>>,
    files: Vec<OwnedFd>,
    checks: Checks,
}

/// What a plan holds once it is known that `bwrap` can take it.
pub struct Finished {
    /// The number of the open file that holds the arguments of the plan, each ended by a zero byte.
    pub arguments: String,
    pub files: Vec<OwnedFd>,
    pub checks: Checks,
}

impl Plan {
    /// Returns the plan of the whole tent, with each place of the list opened. The ground must be that of the list.
    pub fn of(list: &List, ground: &Ground) -> Result<Self, Refusal> {
        let mut plan = Self {
            arguments: Vec::new(),
            files: Vec::new(),
            checks: Checks::default(),
        };
        plan.add_ground(list, ground)?;
        plan.add_files(list)?;
        stay::add_mounts(list, &mut plan)?;
        let sealed = places::add_mounts(list, &mut plan)?;
        shim::add_mounts(list, &mut plan)?;
        caller::add_mounts(list, &mut plan)?;
        // The shim can lie in a folder that these make read-only.
        plan.arguments.extend(sealed);
        rooms::seal_own_folders(list, &ground.home, &mut plan);
        plan.add(&[b"--remount-ro", b"/"]);
        Ok(plan)
    }

    /// Adds arguments that need no open file.
    pub fn add(&mut self, arguments: &[&[u8]]) {
        let arguments = arguments.iter().map(|argument| argument.to_vec());
        self.arguments.extend(arguments);
    }

    /// Hands over an open file, and returns the text of the number that one argument may name it by.
    pub fn pass(&mut self, file: OwnedFd) -> Result<String, Refusal> {
        let number = file.as_raw_fd();
        if let Some(most) = limit::hard()
            && u64::from(number.unsigned_abs()) + SPARE_FILES >= most
        {
            return Err(Refusal::new(format!(
                "the tent needs more open files than it can have, and the hard limit is {most}: \
                 raise the limit, which ulimit -Hn shows, or open fewer places with --write"
            )));
        }
        self.files.push(file);
        Ok(number.to_string())
    }

    /// Returns what must be true of the mounts of the tent, so that the places can add their checks to it.
    pub fn checks_mut(&mut self) -> &mut Checks {
        &mut self.checks
    }

    /// Returns what the plan holds, unless `bwrap` cannot take that many arguments.
    /// The list must be the one that the plan was made from.
    pub fn finish(mut self, list: &List) -> Result<Finished, Refusal> {
        if self.arguments.len() + ARGUMENTS_BESIDE >= MOST_ARGUMENTS {
            let count = list.finished.places.len();
            let (folder, most) = places::fullest_folder(list);
            let folder = readable(folder);
            return Err(Refusal::new(format!(
                "the tent has {count} places, which is more than bwrap can take, and {most} of them lie in {folder}: \
                 open or close a whole folder in place of what lies in it, or open fewer places with --write"
            )));
        }
        let mut text = Vec::new();
        for argument in &self.arguments {
            text.extend_from_slice(argument);
            text.push(0);
        }
        // A pipe would block this process for as long as nobody reads it, and a user with many pipes gets small ones.
        let arguments = self.pass(open::content(&text)?)?;
        Ok(Finished {
            arguments,
            files: self.files,
            checks: self.checks,
        })
    }

    /// Adds the namespaces, the filter of the tent's kind, and the folders and links that each tent has of its own.
    fn add_ground(&mut self, list: &List, ground: &Ground) -> Result<(), Refusal> {
        self.add(&[
            b"--unshare-user",
            b"--unshare-pid",
            b"--unshare-net",
            b"--unshare-ipc",
            b"--unshare-uts",
            b"--unshare-cgroup-try",
            b"--hostname",
            b"localhost",
            b"--die-with-parent",
            b"--chdir",
            b"/",
        ]);
        let filter = filter::to_bytes(&list.kind.filter());
        let filter = self.pass(open::content(&filter)?)?;
        self.add(&[b"--seccomp", filter.as_bytes()]);
        self.add(&[b"--proc", b"/proc", b"--dev", b"/dev"]);
        self.add(&[b"--perms", b"1777", b"--tmpfs", b"/tmp"]);
        if ground.home != b"/" {
            self.add(&[b"--perms", b"0700", b"--tmpfs", &ground.home]);
        }
        for link in &ground.links {
            self.add(&[b"--symlink", &link.target, &link.path]);
        }
        Ok(())
    }

    /// Adds the small files of the tent, and this program's own.
    fn add_files(&mut self, list: &List) -> Result<(), Refusal> {
        for file in list.files() {
            let content = self.pass(open::content(&file.content)?)?;
            self.add(&[b"--perms", b"0444"]);
            self.add(&[b"--file", content.as_bytes(), file.path.as_bytes()]);
        }
        if list.kind == Made::Tent {
            self.add(&[b"--symlink", OWN_FILE.as_bytes(), SEARCHED_LINK.as_bytes()]);
        }
        self.mount_own_file(OWN_FILE.as_bytes())
    }

    /// Adds the mount of an open file or folder at the full path `target` in the tent.
    /// It may be mounted several times.
    pub fn mount(&mut self, option: &[u8], from: &OwnedFd, target: &[u8]) -> Result<(), Refusal> {
        // bwrap closes a file once it has mounted it.
        let copy = from
            .try_clone()
            .map_err(|error| Refusal::because("a place cannot be held open", error))?;
        let number = self.pass(copy)?;
        self.add(&[option, number.as_bytes(), target]);
        Ok(())
    }

    /// Adds the mount of what lies at a path outside, at the full path `target`, where nobody in the tent can change it.
    pub fn mount_to_read(&mut self, path: &FullPath, target: &[u8]) -> Result<(), Refusal> {
        self.mount_checked(&open::place(path.as_bytes())?, path.as_bytes(), target)
    }

    /// Adds the mount of this program's own file at the full path `target`, where nobody in the tent can change it.
    pub fn mount_own_file(&mut self, target: &[u8]) -> Result<(), Refusal> {
        self.mount_checked(&open::own_file()?, target, target)
    }

    /// Adds the read-only mount of an open file or folder at the full path `target`, and the check of it.
    /// `path` names it in a refusal.
    fn mount_checked(&mut self, from: &OwnedFd, path: &[u8], target: &[u8]) -> Result<(), Refusal> {
        let facts = places::facts_of(from, path)?;
        self.mount(b"--ro-bind-fd", from, target)?;
        self.checks.add_mount(target, facts, true);
        Ok(())
    }
}
