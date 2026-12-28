//! Turns a list into the arguments and the open files that `bwrap` makes the tent from.

use std::os::fd::{AsRawFd, OwnedFd};

use super::open;
use crate::limit;
use crate::list::{FullPath, Kind, List};
use crate::places::{self, Checks};
use crate::refusal::Refusal;
use crate::{shim, stay};

/// Where this program's own file lies in the tent.
pub const OWN_FILE: &str = "/run/tenter/tenter";

/// The number of arguments that is too many for `bwrap`.
const MOST_ARGUMENTS: usize = 9000;

/// How many arguments `bwrap` gets beside those of the plan: its own name, where to read the plan, and what to start.
const ARGUMENTS_BESIDE: usize = 7;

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
    pub arguments: Vec<Vec<u8>>,
    pub files: Vec<OwnedFd>,
    pub checks: Checks,
}

impl Plan {
    /// Returns the plan of the whole tent, with each place of the list opened.
    pub fn of(list: &List) -> Result<Self, Refusal> {
        let mut plan = Self {
            arguments: Vec::new(),
            files: Vec::new(),
            checks: Checks::default(),
        };
        plan.add_ground(list)?;
        plan.add_files(list)?;
        stay::add_mounts(list, &mut plan)?;
        plan.add_places(list)?;
        shim::add_mounts(list, &mut plan)?;
        places::add_covers(list, &mut plan)?;
        plan.add(&[b"--remount-ro", b"/"]);
        Ok(plan)
    }

    /// Adds arguments that need no open file.
    pub fn add(&mut self, arguments: &[&[u8]]) {
        let arguments = arguments.iter().map(|argument| argument.to_vec());
        self.arguments.extend(arguments);
    }

    /// Hands over an open file, and returns the text of the number that arguments name it by.
    pub fn pass(&mut self, file: OwnedFd) -> Result<String, Refusal> {
        let number = file.as_raw_fd();
        if let Some(most) = limit::hard()
            && u64::from(number.unsigned_abs()) + SPARE_FILES >= most
        {
            return Err(Refusal::new(format!(
                "the tent needs more open files than the hard limit of {most}: \
                 raise the limit, which ulimit -Hn shows, or open fewer places"
            )));
        }
        self.files.push(file);
        Ok(number.to_string())
    }

    /// Returns what the plan holds, unless `bwrap` cannot take that many arguments.
    pub fn finish(self) -> Result<Finished, Refusal> {
        let count = self.arguments.len() + ARGUMENTS_BESIDE;
        if count >= MOST_ARGUMENTS {
            return Err(Refusal::new(format!(
                "the tent takes {count} arguments, and bwrap takes fewer than {MOST_ARGUMENTS}: open fewer places"
            )));
        }
        Ok(Finished {
            arguments: self.arguments,
            files: self.files,
            checks: self.checks,
        })
    }

    /// Adds the namespaces, the filter, and the folders that each tent has of its own.
    fn add_ground(&mut self, list: &List) -> Result<(), Refusal> {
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
        let filter = self.pass(open::content(list.filter.as_bytes())?)?;
        self.add(&[b"--seccomp", filter.as_bytes()]);
        self.add(&[b"--proc", b"/proc", b"--dev", b"/dev"]);
        self.add(&[b"--perms", b"1777", b"--tmpfs", b"/tmp"]);
        let home = list.home.as_bytes();
        if home != b"/" {
            self.add(&[b"--perms", b"0700", b"--tmpfs", home]);
        }
        Ok(())
    }

    /// Adds the small files that the list holds, and this program's own.
    fn add_files(&mut self, list: &List) -> Result<(), Refusal> {
        for file in &list.files {
            let content = self.pass(open::content(file.content.as_bytes())?)?;
            self.add(&[b"--perms", b"0444"]);
            self.add(&[b"--file", content.as_bytes(), file.path.as_bytes()]);
        }
        self.mount_own_file(OWN_FILE.as_bytes())
    }

    /// Adds the places of the list, each folder before what lies in it.
    fn add_places(&mut self, list: &List) -> Result<(), Refusal> {
        for place in &list.places {
            match &place.kind {
                Kind::Read => self.mount(b"--ro-bind-fd", &place.path)?,
                Kind::Write => {
                    places::hold_folders(list, place, self)?;
                    self.mount(b"--bind-fd", &place.path)?;
                }
                Kind::Link(target) => {
                    self.add(&[b"--symlink", target.as_bytes(), place.path.as_bytes()]);
                }
                _ => places::add_mount(list, place, self)?,
            }
        }
        Ok(())
    }

    /// Adds the mount of what lies at a path outside, at the same path in the tent.
    pub fn mount(&mut self, option: &[u8], path: &FullPath) -> Result<(), Refusal> {
        self.mount_at(option, path, path.as_bytes())
    }

    /// Adds the mount of what lies at a path outside, at the full path `target` in the tent.
    pub fn mount_at(
        &mut self,
        option: &[u8],
        path: &FullPath,
        target: &[u8],
    ) -> Result<(), Refusal> {
        let number = self.pass(open::place(path)?)?;
        self.add(&[option, number.as_bytes(), target]);
        Ok(())
    }

    /// Adds the mount of this program's own file at the full path `target`, where nobody in the tent can change it.
    pub fn mount_own_file(&mut self, target: &[u8]) -> Result<(), Refusal> {
        let number = self.pass(open::own_file()?)?;
        self.add(&[b"--ro-bind-fd", number.as_bytes(), target]);
        Ok(())
    }
}
