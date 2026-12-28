//! Turns a list into the arguments and the open files that `bwrap` makes the tent from.

use std::os::fd::{AsRawFd, OwnedFd};

use super::open;
use crate::limit;
use crate::list::{FullPath, List};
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
        // The covers come after the places, so that no mount of a folder hides one of them, and the seals come
        // last, once all that lies in the closed and empty folders is mounted.
        let covers = places::plan_covers(list, &mut plan)?;
        // The shim stands in the place of git, so the check of a mount of git itself there would fail.
        let mut left_out = covers.paths;
        left_out.extend(list.git.iter().map(|git| git.as_bytes().to_vec()));
        let sealed = places::plan_places(list, &mut plan, &left_out)?;
        shim::add_mounts(list, &mut plan)?;
        plan.arguments.extend(covers.arguments);
        plan.arguments.extend(sealed);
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

    /// Returns what must be true of the mounts of the tent, so that the places can add their checks to it.
    pub fn checks_mut(&mut self) -> &mut Checks {
        &mut self.checks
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

    /// Adds the mount of what lies at a path outside, at the full path `target` in the tent.
    pub fn mount_at(
        &mut self,
        option: &[u8],
        path: &FullPath,
        target: &[u8],
    ) -> Result<(), Refusal> {
        let number = self.pass(open::place(path.as_bytes())?)?;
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
