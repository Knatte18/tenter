//! What must be true of the mounts of a tent, and the check of it from outside before the program starts.

use std::fmt::Display;
use std::os::fd::{AsFd, OwnedFd};

use rustix::fs::{
    AtFlags, CWD, FsWord, Mode, OFlags, StatxAttributes, StatxFlags, fstatfs, open, statx,
};
use rustix::io::Errno;
use rustix::process::Pid;

use crate::escape;
use crate::list::is_covered;
use crate::refusal::Refusal;
use crate::tent::open::without_links;

/// The kinds of a folder and a plain file, as they stand in a file's mode.
const FOLDER: u16 = 0o040_000;
const PLAIN_FILE: u16 = 0o100_000;

/// The flag in a file system's own flags that marks it read-only, and the kind of a file system in memory.
const READ_ONLY: i64 = 1;
const IN_MEMORY: FsWord = 0x0102_1994;

/// What is known about an open file or folder, and about the mount it was reached through.
pub struct Facts {
    device: (u32, u32),
    number: u64,
    /// The kind and the rights, as the kernel writes them.
    mode: u16,
    size: u64,
    /// The number of the mount in the list of mounts.
    mount: u64,
    /// Whether the file or folder is the top of its mount.
    is_mount: bool,
    is_read_only: bool,
    /// Whether it lies on no disk.
    is_in_memory: bool,
}

impl Facts {
    /// Returns the facts about an open file, which may be opened for its path alone.
    fn read(file: &OwnedFd) -> rustix::io::Result<Self> {
        let wanted = StatxFlags::BASIC_STATS | StatxFlags::MNT_ID;
        let about = statx(file, "", AtFlags::EMPTY_PATH, wanted)?;
        let around = fstatfs(file)?;
        Ok(Self {
            device: (about.stx_dev_major, about.stx_dev_minor),
            number: about.stx_ino,
            mode: about.stx_mode,
            size: about.stx_size,
            mount: about.stx_mnt_id,
            is_mount: about.stx_attributes.contains(StatxAttributes::MOUNT_ROOT),
            is_read_only: around.f_flags & READ_ONLY != 0,
            is_in_memory: around.f_type == IN_MEMORY,
        })
    }

    /// Returns the facts about what lies at `path` when `root` is the top folder, and refuses a link on the way.
    fn at(root: &OwnedFd, path: &[u8]) -> rustix::io::Result<Self> {
        let path = [b".".as_slice(), path].concat();
        Self::read(&without_links(root.as_fd(), &path)?)
    }

    /// Reports whether both are the same file or folder on the machine.
    fn is_same_file(&self, other: &Self) -> bool {
        self.device == other.device && self.number == other.number
    }
}

/// Returns the facts about an open file, which may be opened for its path alone.
/// `path` names it in a refusal.
pub fn facts_of(file: &OwnedFd, path: &[u8]) -> Result<Facts, Refusal> {
    Facts::read(file).map_err(|error| {
        let shown = escape::text(path);
        Refusal::because(&format!("the place {shown} cannot be read"), error)
    })
}

/// Reports whether `error` means that nothing lies at a path any more.
pub fn is_gone(error: Errno) -> bool {
    matches!(error, Errno::NOENT | Errno::NOTDIR)
}

/// What must hold of the mounts of a tent, to be checked once it is made.
#[derive(Default)]
pub struct Checks {
    visible: Vec<Visible>,
    hidden: Vec<Hidden>,
    covers: Vec<Cover>,
}

/// A check about what a program in the tent finds at a path.
struct Visible {
    path: Vec<u8>,
    holds: Box<dyn Fn(&Facts) -> bool>,
}

/// A check about a mount at a source's own path that another mount can cover, told from the list of mounts.
struct Hidden {
    path: Vec<u8>,
    /// The number, outside, of the mount that the source lies in.
    mount: u64,
    must_be_read_only: bool,
}

/// A socket outside that the tent must not show.
struct Cover {
    path: Vec<u8>,
    known: Facts,
    /// While the socket is open, no new file can get its number.
    _held: OwnedFd,
}

impl Checks {
    /// Adds the check of a source that is mounted at `path`.
    pub fn add_mount(&mut self, path: &[u8], known: Facts, is_read_only: bool) {
        self.add_visible(path, move |seen| {
            seen.is_mount
                && seen.is_same_file(&known)
                && seen.is_read_only == (is_read_only || known.is_read_only)
        });
    }

    /// Adds the check of an empty folder in memory with the rights that closes or covers `path`.
    pub fn add_closed_folder(&mut self, path: &[u8], rights: u16) {
        self.add_visible(path, move |seen| {
            is_sealed(seen) && seen.mode == FOLDER | rights
        });
    }

    /// Adds the check of an empty file in memory that closes `path`.
    pub fn add_closed_file(&mut self, path: &[u8]) {
        self.add_visible(path, |seen| {
            is_sealed(seen) && seen.mode == PLAIN_FILE && seen.size == 0
        });
    }

    /// Adds the check of a file in memory that covers the real file at `path`.
    pub fn add_copy(&mut self, path: &[u8], real: Facts) {
        self.add_visible(path, move |seen| {
            seen.is_mount && seen.is_in_memory && !seen.is_same_file(&real)
        });
    }

    /// Adds the check of a read-only file in memory at `path`.
    pub fn add_sealed_copy(&mut self, path: &[u8]) {
        self.add_visible(path, is_sealed);
    }

    /// Adds the check of a folder of the tent's own at `path` that nothing can be written in.
    pub fn add_read_only(&mut self, path: &[u8]) {
        self.add_visible(path, |seen| seen.is_mount && seen.is_read_only);
    }

    /// Adds a check about what is found at `path`.
    fn add_visible(&mut self, path: &[u8], holds: impl Fn(&Facts) -> bool + 'static) {
        self.visible.push(Visible {
            path: path.to_vec(),
            holds: Box::new(holds),
        });
    }

    /// Adds the check of a source that is mounted at its own `path` and may be covered there.
    pub fn add_hidden(&mut self, path: &[u8], known: &Facts, must_be_read_only: bool) {
        self.hidden.push(Hidden {
            path: path.to_vec(),
            mount: known.mount,
            must_be_read_only,
        });
    }

    /// Adds the check that the socket at `path` is covered. `held` is the open socket, with its `known` facts.
    pub fn add_cover(&mut self, path: &[u8], held: OwnedFd, known: Facts) {
        self.covers.push(Cover {
            path: path.to_vec(),
            known,
            _held: held,
        });
    }

    /// Reports whether a socket to cover no longer lies outside where it did.
    pub fn has_lost_socket(&self) -> bool {
        self.covers.iter().any(|one| {
            let now = without_links(CWD, &one.path).and_then(|file| Facts::read(&file));
            !now.is_ok_and(|now| now.is_same_file(&one.known))
        })
    }

    /// Returns an error for the first mount of the tent that is not what it should be, or that cannot be told.
    /// `process` is the tent's first process, which must be waiting for its start message.
    pub fn run(self, process: Pid) -> Result<(), Refusal> {
        let folder = format!("/proc/{}", process.as_raw_nonzero());
        // The mounts that hold folders in place come first, since a link there makes those further in wrong too.
        self.run_hidden(&format!("{folder}/mountinfo"))?;
        let as_folder = OFlags::PATH | OFlags::DIRECTORY | OFlags::CLOEXEC;
        let root = open(format!("{folder}/root"), as_folder, Mode::empty()).map_err(uncheckable)?;
        for one in &self.visible {
            match Facts::at(&root, &one.path) {
                Ok(seen) if (one.holds)(&seen) => {}
                Ok(_) => return Err(misplaced(&one.path)),
                Err(error) => return Err(untold(&one.path, error)),
            }
        }
        self.run_covers(&root)
    }

    /// Returns an error for the first socket that is still shown when `root` is the top folder.
    /// A new socket in its place is no fault, since the kernel removes a cover together with the file under it.
    fn run_covers(&self, root: &OwnedFd) -> Result<(), Refusal> {
        for one in &self.covers {
            match Facts::at(root, &one.path) {
                Ok(seen) if seen.is_same_file(&one.known) => return Err(misplaced(&one.path)),
                Err(error) if !is_gone(error) => return Err(untold(&one.path, error)),
                _ => {}
            }
        }
        Ok(())
    }

    /// Makes the hidden checks on the mounts that the file `mounts_in_tent` lists.
    fn run_hidden(&self, mounts_in_tent: &str) -> Result<(), Refusal> {
        if self.hidden.is_empty() {
            return Ok(());
        }
        let in_tent = read_mounts(mounts_in_tent)?;
        let outside = read_mounts("/proc/self/mountinfo")?;
        for one in &self.hidden {
            let around = outside
                .iter()
                .find(|at| at.number == one.mount && is_covered(&one.path, &at.path))
                .ok_or_else(|| {
                    let reason = format!(
                        "the mount it lies in outside, number {}, is not listed at a folder around it",
                        one.mount
                    );
                    untold(&one.path, reason)
                })?;
            let top = around.top_of(&one.path);
            let is_right = |at: &Mounted| {
                at.path == one.path
                    && at.device == around.device
                    && at.top == top
                    && (at.is_read_only || !one.must_be_read_only)
            };
            if !in_tent.iter().any(is_right) {
                return Err(misplaced(&one.path));
            }
        }
        Ok(())
    }
}

/// Reports whether the facts are those of a read-only mount in memory.
fn is_sealed(seen: &Facts) -> bool {
    seen.is_mount && seen.is_in_memory && seen.is_read_only
}

/// Returns the refusal of a mount at `path` that is wrong.
fn misplaced(path: &[u8]) -> Refusal {
    Refusal::Misplaced {
        path: Some(path.to_vec()),
        why: None,
    }
}

/// Returns the refusal of a mount at `path` that cannot be checked. The reason must be safe to print.
fn untold(path: &[u8], reason: impl Display) -> Refusal {
    Refusal::Misplaced {
        path: Some(path.to_vec()),
        why: Some(reason.to_string()),
    }
}

/// Returns the refusal of a tent whose mounts cannot be checked at all. The reason must be safe to print.
fn uncheckable(reason: impl Display) -> Refusal {
    Refusal::Misplaced {
        path: None,
        why: Some(reason.to_string()),
    }
}

/// A line of a list of mounts.
struct Mounted {
    number: u64,
    /// The major and the minor number, with a colon between.
    device: Vec<u8>,
    /// The path on the device of what is mounted.
    top: Vec<u8>,
    /// Where it is mounted.
    path: Vec<u8>,
    is_read_only: bool,
}

impl Mounted {
    /// Returns the mount that a line of the list describes, and `None` for a line that describes none.
    fn parse(line: &[u8]) -> Option<Self> {
        let fields: Vec<&[u8]> = line.split(|&byte| byte == b' ').collect();
        // The second is the number of the mount around it, and others follow.
        let [number, _, device, top, path, options, ..] = fields[..] else {
            return None;
        };
        Some(Self {
            number: str::from_utf8(number).ok()?.parse().ok()?,
            device: device.to_vec(),
            top: unescape(top),
            path: unescape(path),
            is_read_only: options
                .split(|&byte| byte == b',')
                .any(|option| option == b"ro"),
        })
    }

    /// Returns the path on the device of what lies at `path`, which must lie in the mount.
    fn top_of(&self, path: &[u8]) -> Vec<u8> {
        let without_slash = |path: &[u8]| path.strip_suffix(b"/").unwrap_or(path).len();
        let below = &path[without_slash(&self.path)..];
        if below.is_empty() {
            return self.top.clone();
        }
        [&self.top[..without_slash(&self.top)], below].concat()
    }
}

/// Returns the mounts that a list of mounts in `file` holds.
fn read_mounts(file: &str) -> Result<Vec<Mounted>, Refusal> {
    let content = std::fs::read(file).map_err(uncheckable)?;
    let lines = content.split(|&byte| byte == b'\n');
    lines
        .filter(|line| !line.is_empty())
        .map(|line| {
            Mounted::parse(line).ok_or_else(|| {
                let shown = escape::text(line);
                uncheckable(format!("{file} holds the line {shown}, which is no mount"))
            })
        })
        .collect()
}

/// Returns a path from a list of mounts as it is on the disk, with each `\` and three octal digits turned into its byte.
fn unescape(text: &[u8]) -> Vec<u8> {
    let mut path = Vec::with_capacity(text.len());
    let mut rest = text;
    while let [first, after @ ..] = rest {
        if let [
            b'\\',
            a @ b'0'..=b'3',
            b @ b'0'..=b'7',
            c @ b'0'..=b'7',
            after @ ..,
        ] = rest
        {
            path.push((a - b'0') << 6 | (b - b'0') << 3 | (c - b'0'));
            rest = after;
        } else {
            path.push(*first);
            rest = after;
        }
    }
    path
}
