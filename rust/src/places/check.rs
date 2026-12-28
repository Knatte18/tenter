//! What must be true of the mounts of a tent, and the check of it from outside before the program starts.

use std::collections::HashMap;
use std::io;
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};

use rustix::fs::{
    AtFlags, FsWord, Mode, OFlags, ResolveFlags, StatxAttributes, StatxFlags, fstatfs, open,
    openat2, statx,
};
use rustix::io::Errno;
use rustix::process::Pid;

use super::path_covers;
use crate::escape;
use crate::refusal::Refusal;

/// The bit of a file's mode that holds its kind, and the kind of a plain file.
const KIND_MASK: u16 = 0o170000;
const PLAIN_FILE: u16 = 0o100000;

/// The flag in a file system's own flags that marks it read-only, and the kind of a file system in memory.
const READ_ONLY: i64 = 1;
const IN_MEMORY: FsWord = 0x0102_1994;

/// ENOENT and ENOTDIR, which the kernel gives when nothing lies at a path any more.
const NOT_THERE: [i32; 2] = [2, 20];

/// What is known about an open file or folder, and about the mount it was reached through.
pub struct Facts {
    device: (u32, u32),
    number: u64,
    /// mode holds the kind and the rights, as the kernel writes them.
    mode: u16,
    size: u64,
    /// mount is the number of the mount in the list of mounts.
    mount: u64,
    /// is_mount is true when the file or folder is the top of its mount.
    is_mount: bool,
    is_read_only: bool,
    /// is_in_memory is true for a file or folder that lies on no disk.
    is_in_memory: bool,
}

impl Facts {
    /// Reports whether both are the same file or folder on the machine.
    fn is_same_file(&self, other: &Self) -> bool {
        self.device == other.device && self.number == other.number
    }
}

/// Returns the facts about an open file, which may be opened for its path alone.
/// `path` names it in a refusal.
pub fn facts_of(file: BorrowedFd, path: &[u8]) -> Result<Facts, Refusal> {
    read_facts(file).map_err(|error| {
        let shown = escape::text(path);
        Refusal::because(&format!("the place {shown} cannot be read"), error)
    })
}

/// Returns the facts about an open file, with the kernel's own error when they cannot be read.
fn read_facts(file: BorrowedFd) -> io::Result<Facts> {
    let about = statx(
        file,
        "",
        AtFlags::EMPTY_PATH,
        StatxFlags::BASIC_STATS | StatxFlags::MNT_ID,
    )?;
    let around = fstatfs(file)?;
    Ok(Facts {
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
    /// mount is the number, outside, of the mount the source lies in.
    mount: u64,
    must_be_read_only: bool,
}

/// A socket outside that the tent must not show, held open so that no new file can get its number.
struct Cover {
    path: Vec<u8>,
    #[expect(
        dead_code,
        reason = "the socket is held only so that its number stays taken"
    )]
    held: OwnedFd,
    known: Facts,
}

impl Checks {
    /// Adds the check of a source that is mounted at `path`.
    pub fn add_mount(&mut self, path: &[u8], known: Facts, is_read_only: bool) {
        self.visible.push(Visible {
            path: path.to_vec(),
            holds: Box::new(move |seen| {
                seen.is_mount
                    && seen.is_same_file(&known)
                    && seen.is_read_only == (is_read_only || known.is_read_only)
            }),
        });
    }

    /// Adds the check of an empty file or folder in memory that closes or covers `path`.
    /// `mode` holds its kind and rights.
    pub fn add_closed(&mut self, path: &[u8], mode: u16) {
        self.visible.push(Visible {
            path: path.to_vec(),
            holds: Box::new(move |seen| {
                let is_empty = mode & KIND_MASK != PLAIN_FILE || seen.size == 0;
                seen.is_mount
                    && seen.is_in_memory
                    && seen.is_read_only
                    && seen.mode == mode
                    && is_empty
            }),
        });
    }

    /// Adds the check of a file in memory that covers the real file at `path`.
    pub fn add_copy(&mut self, path: &[u8], real: Facts) {
        self.visible.push(Visible {
            path: path.to_vec(),
            holds: Box::new(move |seen| {
                seen.is_mount && seen.is_in_memory && !seen.is_same_file(&real)
            }),
        });
    }

    /// Adds the check of a read-only file in memory at `path`.
    pub fn add_sealed_copy(&mut self, path: &[u8]) {
        self.visible.push(Visible {
            path: path.to_vec(),
            holds: Box::new(|seen| seen.is_mount && seen.is_in_memory && seen.is_read_only),
        });
    }

    /// Adds the check of a source that is mounted at its own `path` and may be covered there.
    pub fn add_hidden(&mut self, known: &Facts, path: &[u8], must_be_read_only: bool) {
        self.hidden.push(Hidden {
            path: path.to_vec(),
            mount: known.mount,
            must_be_read_only,
        });
    }

    /// Adds the check that the socket at `path` is covered. `held` holds the socket open, with its `known` facts.
    pub fn add_cover(&mut self, path: &[u8], held: OwnedFd, known: Facts) {
        self.covers.push(Cover {
            path: path.to_vec(),
            held,
            known,
        });
    }

    /// Returns an error for the first mount of the tent that is not what it should be, or that cannot be told.
    /// `process` is the tent's first process, which must be waiting for its start message.
    pub fn run(&self, process: Pid) -> Result<(), Refusal> {
        let folder = format!("/proc/{}", process.as_raw_nonzero().get());
        // The mounts that hold folders in place come first, since a link there makes those further in wrong too.
        self.run_hidden(&folder)?;
        let root = open(
            format!("{folder}/root"),
            OFlags::PATH | OFlags::DIRECTORY | OFlags::CLOEXEC,
            Mode::empty(),
        )
        .map_err(|error| cannot_check(io::Error::from(error)))?;
        for one in &self.visible {
            let seen = facts_in(root.as_fd(), &one.path)
                .map_err(|error| misplaced(&one.path, Some(error)))?;
            if !(one.holds)(&seen) {
                return Err(misplaced(&one.path, None));
            }
        }
        self.run_covers(root.as_fd())
    }

    /// Returns an error for the first socket that is still shown when `root` is the top folder.
    /// A new socket in its place is no fault, since the kernel removes a cover together with the file under it.
    fn run_covers(&self, root: BorrowedFd) -> Result<(), Refusal> {
        for one in &self.covers {
            match facts_in(root, &one.path) {
                Err(error) if is_gone(&error) => {}
                Err(error) => return Err(misplaced(&one.path, Some(error))),
                Ok(seen) if seen.is_same_file(&one.known) => {
                    return Err(misplaced(&one.path, None));
                }
                Ok(_) => {}
            }
        }
        Ok(())
    }

    /// Makes the hidden checks on the mounts that the tent's process lists under `folder` in `/proc`.
    fn run_hidden(&self, folder: &str) -> Result<(), Refusal> {
        if self.hidden.is_empty() {
            return Ok(());
        }
        let in_tent = read_mounts(&format!("{folder}/mountinfo"))?;
        let outside = read_mounts("/proc/self/mountinfo")?;
        let mut at_path: HashMap<&[u8], Vec<&Mounted>> = HashMap::new();
        for one in &in_tent {
            at_path.entry(&one.path).or_default().push(one);
        }
        let mut by_number: HashMap<u64, &Mounted> = HashMap::new();
        for one in &outside {
            by_number.insert(one.number, one);
        }
        for one in &self.hidden {
            let shown = escape::text(&one.path);
            let Some(around) = by_number.get(&one.mount) else {
                return Err(Refusal::new(format!(
                    "the mount of {shown} cannot be checked: the mount it lies in outside, number {}, \
                     is not listed at a folder around it",
                    one.mount
                )));
            };
            if !path_covers(&around.path, &one.path) {
                return Err(Refusal::new(format!(
                    "the mount of {shown} cannot be checked: the mount it lies in outside, number {}, \
                     is not listed at a folder around it",
                    one.mount
                )));
            }
            let rest = one.path.strip_prefix(&around.path[..]).unwrap_or(&one.path);
            let top = join_top(&around.top, rest);
            let is_right = |at: &&Mounted| {
                at.device == around.device
                    && at.top == top
                    && (at.is_read_only || !one.must_be_read_only)
            };
            if !at_path
                .get(&one.path[..])
                .is_some_and(|all| all.iter().any(is_right))
            {
                return Err(misplaced(&one.path, None));
            }
        }
        Ok(())
    }
}

/// Returns the facts about what lies at `path` when `root` is the top folder, and refuses a link on the way.
fn facts_in(root: BorrowedFd, path: &[u8]) -> io::Result<Facts> {
    let mut name = vec![b'.'];
    name.extend_from_slice(path);
    let opened = loop {
        match openat2(
            root,
            &name[..],
            OFlags::PATH | OFlags::CLOEXEC,
            Mode::empty(),
            ResolveFlags::NO_SYMLINKS,
        ) {
            Ok(file) => break file,
            // The second means that something was renamed meanwhile, so that the kernel could not be sure of the path.
            Err(Errno::INTR | Errno::AGAIN) => {}
            Err(error) => return Err(error.into()),
        }
    };
    read_facts(opened.as_fd())
}

/// Reports whether `error` means that nothing lies at a path any more.
fn is_gone(error: &io::Error) -> bool {
    error
        .raw_os_error()
        .is_some_and(|number| NOT_THERE.contains(&number))
}

/// Returns the refusal of a mount at `path` that is wrong, or that cannot be checked when `error` is set.
fn misplaced(path: &[u8], error: Option<io::Error>) -> Refusal {
    let shown = escape::text(path);
    match error {
        Some(error) => Refusal::because(&format!("the mount of {shown} cannot be checked"), error),
        None => Refusal::new(format!("the mount of {shown} did not land where it should")),
    }
}

/// Returns the refusal of a tent whose mounts cannot be checked at all.
fn cannot_check(error: io::Error) -> Refusal {
    Refusal::because("the mounts of the tent cannot be checked", error)
}

/// A line of a list of mounts.
struct Mounted {
    number: u64,
    /// device is written as a major and a minor number with a colon between.
    device: Vec<u8>,
    /// top is the path on the device of what is mounted.
    top: Vec<u8>,
    /// path is where it is mounted.
    path: Vec<u8>,
    is_read_only: bool,
}

/// Returns the mounts that a list of mounts in `file` holds.
fn read_mounts(file: &str) -> Result<Vec<Mounted>, Refusal> {
    let failed = |error| cannot_check(error);
    let content = std::fs::read(file).map_err(failed)?;
    let mut all = Vec::new();
    for line in content.split(|&byte| byte == b'\n') {
        if line.is_empty() {
            continue;
        }
        // The fields are the number, the one around it, the device, the top, the path and the options, and others follow.
        let fields: Vec<&[u8]> = line.splitn(7, |&byte| byte == b' ').collect();
        if fields.len() < 6 {
            return Err(cannot_check(io::Error::other(
                "a line of the list of mounts has too few fields",
            )));
        }
        let number = std::str::from_utf8(fields[0])
            .ok()
            .and_then(|text| text.parse().ok())
            .ok_or_else(|| cannot_check(io::Error::other("a mount has no number")))?;
        all.push(Mounted {
            number,
            device: fields[2].to_vec(),
            top: unescape_mount(fields[3]),
            path: unescape_mount(fields[4]),
            is_read_only: fields[5]
                .split(|&byte| byte == b',')
                .any(|option| option == b"ro"),
        });
    }
    Ok(all)
}

/// Returns a path from a list of mounts as it is on the disk, with each `\` and three octal digits turned into its byte.
fn unescape_mount(text: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(text.len());
    let mut rest = text;
    while let Some((&first, after)) = rest.split_first() {
        if let (b'\\', [a @ b'0'..=b'3', b @ b'0'..=b'7', c @ b'0'..=b'7', ..]) = (first, after) {
            out.push((a - b'0') << 6 | (b - b'0') << 3 | (c - b'0'));
            rest = &after[3..];
        } else {
            out.push(first);
            rest = after;
        }
    }
    out
}

/// Returns the path of `rest` under the folder `top`, as the top of a mount under the one around it.
fn join_top(top: &[u8], rest: &[u8]) -> Vec<u8> {
    if rest.is_empty() {
        return top.to_vec();
    }
    let mut out = top.strip_suffix(b"/").unwrap_or(top).to_vec();
    if !rest.starts_with(b"/") {
        out.push(b'/');
    }
    out.extend_from_slice(rest);
    out
}
