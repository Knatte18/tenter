//! Opens what is mounted in a tent, so that what was opened is what is mounted.

use std::ffi::OsStr;
use std::fs::{self, File};
use std::io::{self, Seek, Write};
use std::os::fd::{BorrowedFd, OwnedFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::MetadataExt;

use rustix::fs::{CWD, MemfdFlags, Mode, OFlags, ResolveFlags, memfd_create, openat2};
use rustix::io::Errno;

use crate::escape;
use crate::refusal::Refusal;

/// The link that the kernel makes to the file that a process runs from.
const RUNNING_FILE: &str = "/proc/self/exe";

/// What the kernel adds to the name of a file that is gone.
const GONE: &[u8] = b" (deleted)";

/// Opens the file or folder at a path for use as a path, and refuses a path with a link in it.
pub fn place(path: &[u8]) -> Result<OwnedFd, Refusal> {
    without_links(CWD, path).map_err(|error| unopened(path, error))
}

/// Opens the file or folder at a path that may start in `folder`, for use as a path.
/// A path with a link in it is the error `LOOP`.
pub fn without_links(folder: BorrowedFd, path: &[u8]) -> rustix::io::Result<OwnedFd> {
    without_links_as(folder, path, OFlags::PATH | OFlags::CLOEXEC)
}

/// Opens what lies at a path that may start in `folder`, in the way that the flags say, and makes nothing.
/// A path with a link in it is the error `LOOP`.
pub fn without_links_as(
    folder: BorrowedFd,
    path: &[u8],
    flags: OFlags,
) -> rustix::io::Result<OwnedFd> {
    loop {
        match openat2(
            folder,
            path,
            flags,
            Mode::empty(),
            ResolveFlags::NO_SYMLINKS,
        ) {
            // The second means that something was renamed meanwhile, so that the kernel could not be sure of the path.
            Err(Errno::INTR | Errno::AGAIN) => {}
            opened => return opened,
        }
    }
}

/// Returns the refusal of a place at `path` that could not be opened because of the error.
pub fn unopened(path: &[u8], error: Errno) -> Refusal {
    let shown = escape::text(path);
    if error == Errno::LOOP {
        return Refusal::new(format!(
            "something changed a folder while the tent was made, so run the command again: \
             there is a link on the way to {shown}"
        ));
    }
    Refusal::because(&format!("the place {shown} cannot be opened"), error)
}

/// Opens the file that this process runs from, and refuses when another one has taken its place.
pub fn own_file() -> Result<OwnedFd, Refusal> {
    let unreadable = |error| Refusal::because("tenter-tent's own file cannot be opened", error);
    let name = fs::read_link(RUNNING_FILE).map_err(unreadable)?;
    // The call that refuses links cannot open this one.
    let opened = rustix::fs::open(RUNNING_FILE, OFlags::PATH | OFlags::CLOEXEC, Mode::empty())
        .map_err(|error| unreadable(error.into()))?;
    let opened = File::from(opened);
    let running = opened.metadata().map_err(unreadable)?;
    let is_same = fs::metadata(&name)
        .is_ok_and(|named| (named.dev(), named.ino()) == (running.dev(), running.ino()));
    if !is_same {
        let name = name.as_os_str().as_bytes();
        let path = name.strip_suffix(GONE).unwrap_or(name).to_vec();
        return Err(Refusal::Replaced { path });
    }
    Ok(opened.into())
}

/// Returns an open file in memory that holds the content, and is read from its start.
pub fn content(content: &[u8]) -> Result<OwnedFd, Refusal> {
    let write = || -> io::Result<OwnedFd> {
        let name = OsStr::new("content");
        let mut file = File::from(memfd_create(name, MemfdFlags::CLOEXEC)?);
        file.write_all(content)?;
        file.rewind()?;
        Ok(file.into())
    };
    write().map_err(|error| Refusal::because("a file in memory cannot be made", error))
}
