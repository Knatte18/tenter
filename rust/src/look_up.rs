//! Looks up paths one name at a time, tells which links lie on the way, and reads what lies in a folder.
//! It also says why a path cannot be looked at, and what the user can do about it.
//! A path is its bytes, so that paths sort byte by byte.

use std::collections::VecDeque;
use std::error::Error;
use std::ffi::OsStr;
use std::fmt;
use std::fs;
use std::io::{self, ErrorKind};
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};

use rustix::fs::{Access, access};
use rustix::io::Errno;
use rustix::process::geteuid;

use crate::escape::readable;

/// The most links one path can lead through, as in the kernel.
const MAX_LINKS: usize = 40;

/// A symbolic link on the way to a path.
#[derive(Clone, Debug)]
pub struct Link {
    /// Where the link lies. The folder it lies in is looked up.
    pub path: Vec<u8>,
    /// What the link holds, as it stands on the disk.
    pub target: Vec<u8>,
}

/// What a path leads to.
pub struct Found {
    /// Holds no link. The names that are missing stand last in it.
    pub path: Vec<u8>,
    /// Whether no name is missing.
    pub exists: bool,
    /// In the order they are followed.
    pub links: Vec<Link>,
}

/// An error about rights, with where it was met and the links that were followed before it.
#[derive(Debug)]
struct Denied {
    at: Vec<u8>,
    links: Vec<Link>,
    error: io::Error,
}

impl fmt::Display for Denied {
    fn fmt(&self, formatter: &mut fmt::Formatter) -> fmt::Result {
        self.error.fmt(formatter)
    }
}

impl Error for Denied {
    fn source(&self) -> Option<&(dyn Error + 'static)> {
        Some(&self.error)
    }
}

/// Follows each link in the path, which must be full.
/// A name that is missing is no error, unless a `..` follows it, which gives `ENOENT`.
/// A file in the place of a folder gives `ENOTDIR`, and links that lead in a ring give `ELOOP`.
pub fn look_up(path: &Path) -> io::Result<Found> {
    let mut names: VecDeque<Vec<u8>> = parts(path.as_os_str().as_bytes());
    let mut reached = b"/".to_vec();
    let mut links: Vec<Link> = Vec::new();
    while let Some(name) = names.pop_front() {
        if name == b".." {
            reached = parent(&reached).to_vec();
            continue;
        }
        let next = join(&reached, &name);
        let about = match fs::symlink_metadata(as_path(&next)) {
            Ok(about) => about,
            Err(error) if error.kind() == ErrorKind::NotFound => {
                // The kernel goes up from a name only when the name is there.
                if names.iter().any(|later| later == b"..") {
                    return Err(Errno::NOENT.into());
                }
                let path = names.iter().fold(next, |path, later| join(&path, later));
                return Ok(Found {
                    path,
                    exists: false,
                    links,
                });
            }
            Err(error) => return Err(with_links(error, &next, &links)),
        };
        if !about.is_symlink() {
            reached = next;
            continue;
        }
        if links.len() == MAX_LINKS {
            return Err(Errno::LOOP.into());
        }
        // Some links can be seen and not read, as those of another user's process.
        let target = fs::read_link(as_path(&next))
            .map_err(|error| with_links(error, &next, &links))?
            .into_os_string()
            .into_vec();
        if target.starts_with(b"/") {
            reached = b"/".to_vec();
        }
        let mut followed = parts(&target);
        followed.append(&mut names);
        names = followed;
        links.push(Link { path: next, target });
    }
    Ok(Found {
        path: reached,
        exists: true,
        links,
    })
}

/// Returns where a link in the folder leads when it holds the target, with every link on the way followed.
/// The folder must be looked up. `link_at` returns what the link at a path holds, when one is there.
/// Any other path counts as a folder, also when it is missing, since one can be made there later.
/// `depends_on_asker` tells whether what lies at a path is not the same for every process.
/// Where such a path is followed by `..`, that path itself is returned, since nobody can tell where the way goes on.
/// There is nothing for links that lead in a ring.
pub fn follow(
    folder: &[u8],
    target: &[u8],
    link_at: &dyn Fn(&[u8]) -> Option<Vec<u8>>,
    depends_on_asker: &dyn Fn(&[u8]) -> bool,
) -> Option<Vec<u8>> {
    let mut reached = folder.to_vec();
    let mut names = VecDeque::new();
    let mut next = Some(target.to_vec());
    for _ in 0..MAX_LINKS {
        let Some(target) = next.take() else {
            break;
        };
        if target.starts_with(b"/") {
            reached = b"/".to_vec();
        }
        let mut followed = parts(&target);
        followed.append(&mut names);
        names = followed;
        while next.is_none()
            && let Some(name) = names.pop_front()
        {
            if name == b".." {
                if depends_on_asker(&reached) {
                    return Some(reached);
                }
                reached = parent(&reached).to_vec();
                continue;
            }
            let path = join(&reached, &name);
            next = link_at(&path);
            if next.is_none() {
                reached = path;
            }
        }
    }
    next.is_none().then_some(reached)
}

/// Returns what the link at the path holds, and nothing when no link can be read there.
pub fn read_target(path: &[u8]) -> Option<Vec<u8>> {
    let target = fs::read_link(as_path(path)).ok()?;
    Some(target.into_os_string().into_vec())
}

/// Returns where the first program with the name lies in the folders, before any link is followed.
/// A program is an ordinary file that this user can start.
pub fn find_program(folders: &[PathBuf], name: &OsStr) -> Option<PathBuf> {
    let paths = folders.iter().map(|folder| folder.join(name));
    paths.into_iter().find(|path| {
        look_up(path).is_ok_and(|found| {
            let file = as_path(&found.path);
            found.exists
                && fs::symlink_metadata(file).is_ok_and(|about| about.is_file())
                && access(file, Access::EXEC_OK).is_ok()
        })
    })
}

/// Returns the folders in a value of `PATH`, each once and cleaned, without the relative and the empty ones.
pub fn full_folders(value: &[u8]) -> Vec<PathBuf> {
    let mut folders = Vec::new();
    for folder in value.split(|&byte| byte == b':') {
        if !folder.starts_with(b"/") {
            continue;
        }
        let folder = clean(folder);
        if !folders.contains(&folder) {
            folders.push(folder);
        }
    }
    folders
}

/// Returns the full path without any `.`, `..` and empty part, taking each `..` as written and not as it leads.
pub fn clean(path: &[u8]) -> PathBuf {
    let mut kept: Vec<&[u8]> = Vec::new();
    for name in names(path) {
        match name {
            b"." => {}
            b".." => {
                kept.pop();
            }
            _ => kept.push(name),
        }
    }
    let cleaned = [b"/".as_slice(), &kept.join(&b'/')].concat();
    as_path(&cleaned).to_path_buf()
}

/// Returns the error with `before` as the links that were followed ahead of its own.
/// Only an error about rights keeps them, and `at` is where one that has no place yet was met.
pub fn with_links(error: io::Error, at: &[u8], before: &[Link]) -> io::Error {
    let kind = error.kind();
    if kind != ErrorKind::PermissionDenied {
        return error;
    }
    let mut denied = error.downcast::<Denied>().unwrap_or_else(|error| Denied {
        at: at.to_vec(),
        links: Vec::new(),
        error,
    });
    denied.links.splice(0..0, before.iter().cloned());
    io::Error::new(kind, denied)
}

/// Reports whether the error means that a folder of another user's is closed to this user,
/// so that no program in a tent can open what lies in it either.
pub fn is_out_of_reach(error: &io::Error) -> bool {
    denied(error).is_some_and(|denied| !is_own(parent(&denied.at)))
}

/// Returns the links that led to what cannot be looked up because of the user's own rights, when links did.
pub fn shut_links(error: &io::Error) -> Option<&[Link]> {
    let denied = denied(error).filter(|_| !is_out_of_reach(error))?;
    Some(denied.links.as_slice()).filter(|links| !links.is_empty())
}

/// Returns the path that could not be looked at, with the links that led to it, when the error is about rights.
pub fn reached_before(error: &io::Error) -> Option<Found> {
    denied(error).map(|denied| Found {
        path: denied.at.clone(),
        exists: true,
        links: denied.links.clone(),
    })
}

/// Returns the path where the error was met, the error, and what the user can do about it when that is known.
/// `path` is the full path that was looked at, which counts when the error does not hold a place of its own.
/// When the error was met elsewhere, beyond a link, the text names `path` before that place.
pub fn explain(error: &io::Error, path: &[u8]) -> Vec<u8> {
    let met = denied(error);
    let at = met.map_or(path, |denied| denied.at.as_slice());
    let is_beyond_link = met.is_some_and(|denied| !denied.links.is_empty()) && at != path;
    let mut text = if is_beyond_link {
        [path, b", which leads to ", at].concat()
    } else {
        at.to_vec()
    };
    text.extend_from_slice(format!(": {error}").as_bytes());
    text.extend(way_in(error, at));
    text
}

/// Returns what to add to a text about the error at the full path, when a folder on the way to what the path
/// leads to, also through links, is one of the user's own that they cannot enter:
/// the folder, and how to give the right back. Otherwise it returns nothing.
pub fn way_in(error: &io::Error, path: &[u8]) -> Vec<u8> {
    if error.kind() != ErrorKind::PermissionDenied {
        return Vec::new();
    }
    let looked_up = look_up(as_path(path)).err();
    let met = looked_up.as_ref().and_then(denied);
    let Some(folder) = shut_folder(met.map_or(path, |denied| denied.at.as_slice())) else {
        return Vec::new();
    };
    let start = [b": the folder ".as_slice(), folder, b" cannot be entered: "].concat();
    [start, give_back("x", folder)].concat()
}

/// Returns what to add to a text about something that could not be made in the folder at the full path,
/// when that is the user's own and they have no right to write in it: the folder, and how to give the right back.
/// Otherwise it returns nothing.
pub fn way_to_write(folder: &[u8]) -> Vec<u8> {
    way_to_use(folder, Access::WRITE_OK, b" cannot be written in: ", "w")
}

/// Returns what to add to a text about the folder at the full path, which could not be listed,
/// when that is the user's own and they have no right to read it: the folder, and how to give the right back.
/// Otherwise it returns nothing.
pub fn way_to_read(folder: &[u8]) -> Vec<u8> {
    way_to_use(folder, Access::READ_OK, b" cannot be read: ", "rx")
}

/// Returns the folder at the full path, the fault and how to give the rights back,
/// when the folder is the user's own and they lack the access. Otherwise it returns nothing.
fn way_to_use(folder: &[u8], needed: Access, fault: &[u8], rights: &str) -> Vec<u8> {
    let is_shut = access(as_path(folder), needed) == Err(Errno::ACCESS);
    if !is_shut || !is_own(folder) {
        return Vec::new();
    }
    let start = [b": the folder ".as_slice(), folder, fault].concat();
    [start, give_back(rights, folder)].concat()
}

/// Returns how the user gives themselves the right, in letters as `chmod` takes them, to the folder of their own.
fn give_back(right: &str, folder: &[u8]) -> Vec<u8> {
    // The text is escaped where it is printed, which would make the command name another path.
    if readable(folder).as_bytes() != folder {
        return format!("give its owner the right {right} back").into_bytes();
    }
    let start = format!("give the right back with chmod u+{right} ");
    [start.into_bytes(), as_shell_word(folder)].concat()
}

/// Returns the outermost folder around the full path that this user cannot enter, when it is the user's own.
fn shut_folder(path: &[u8]) -> Option<&[u8]> {
    let around: Vec<&Path> = as_path(path).ancestors().skip(1).collect();
    let shut = around
        .into_iter()
        .rev()
        .find(|folder| access(*folder, Access::EXEC_OK).is_err())?;
    let shut = shut.as_os_str().as_bytes();
    (is_folder(shut) && is_own(shut)).then_some(shut)
}

/// Returns the path as one word of a shell, in quotes when a sign in it could mean something there.
/// It adds no backslash, so escaping the text it stands in leaves the word as it is when it leaves the path so.
pub fn as_shell_word(path: &[u8]) -> Vec<u8> {
    let is_plain = |byte: &u8| byte.is_ascii_alphanumeric() || b"/._-+".contains(byte);
    if path.iter().all(is_plain) {
        return path.to_vec();
    }
    let parts: Vec<&[u8]> = path.split(|&byte| byte == b'\'').collect();
    [b"'".as_slice(), &parts.join(&br#"'"'"'"#[..]), b"'"].concat()
}

/// Reports whether the error means that a path leads nowhere.
pub fn is_dead_end(error: &io::Error) -> bool {
    matches!(
        Errno::from_io_error(error),
        Some(Errno::NOENT | Errno::NOTDIR | Errno::LOOP | Errno::NAMETOOLONG)
    )
}

/// Returns the name of each thing in the folder, and whether it is a folder, sorted by name.
/// It returns nothing for a folder that is gone, and for one of another user's that is closed to this user:
/// no program in a tent can open that one either.
pub fn read_folder(folder: &[u8]) -> io::Result<Vec<(Vec<u8>, bool)>> {
    let entries = list_folder(folder);
    match entries {
        Ok(entries) => {
            let mut entries: Vec<(Vec<u8>, bool)> = entries
                .into_iter()
                .map(|(name, kind)| (name, kind.is_dir()))
                .collect();
            entries.sort();
            Ok(entries)
        }
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(Vec::new()),
        Err(error) if error.kind() == ErrorKind::PermissionDenied && !is_own(folder) => {
            Ok(Vec::new())
        }
        Err(error) => Err(error),
    }
}

/// Returns the name and the kind of each thing in the folder, in no set order.
/// A thing that goes away while the folder is read is left out.
pub fn list_folder(folder: &[u8]) -> io::Result<Vec<(Vec<u8>, fs::FileType)>> {
    let mut listed = Vec::new();
    for entry in fs::read_dir(as_path(folder))? {
        let entry = entry?;
        // Where the file system gives no kind with the name, asking for it looks the thing up again.
        match entry.file_type() {
            Ok(kind) => listed.push((entry.file_name().into_vec(), kind)),
            Err(error) if error.kind() == ErrorKind::NotFound => {}
            Err(error) => {
                let path = join(folder, entry.file_name().as_bytes());
                return Err(with_links(error, &path, &[]));
            }
        }
    }
    Ok(listed)
}

/// Reports whether the path belongs to the user who runs this, who can then change its rights.
pub fn is_own(path: &[u8]) -> bool {
    fs::symlink_metadata(as_path(path)).is_ok_and(|about| about.uid() == geteuid().as_raw())
}

/// Reports whether a folder lies at the path, and not a link to one.
pub fn is_folder(path: &[u8]) -> bool {
    fs::symlink_metadata(as_path(path)).is_ok_and(|about| about.is_dir())
}

/// Returns the path as the standard library takes it.
pub fn as_path(path: &[u8]) -> &Path {
    Path::new(OsStr::from_bytes(path))
}

/// Returns the names that a path consists of.
pub fn names(path: &[u8]) -> impl Iterator<Item = &[u8]> {
    path.split(|&byte| byte == b'/')
        .filter(|name| !name.is_empty())
}

/// Returns the path of what lies in the folder under the name. A name that is `.` or empty gives the folder itself.
pub fn join(folder: &[u8], name: &[u8]) -> Vec<u8> {
    if matches!(name, b"" | b".") {
        return folder.to_vec();
    }
    let above = folder.strip_suffix(b"/").unwrap_or(folder);
    [above, name].join(&b'/')
}

/// Returns the last name of a full path, and nothing for the top folder.
pub fn name_of(path: &[u8]) -> &[u8] {
    let after = path.rsplit(|&byte| byte == b'/').next();
    after.unwrap_or_default()
}

/// Returns the folder around a full path, and the top folder for that one itself.
pub fn parent(path: &[u8]) -> &[u8] {
    let end = path.iter().rposition(|&byte| byte == b'/').unwrap_or(0);
    &path[..end.max(1)]
}

/// Returns the names in a path or in what a link holds, without the empty ones and every `.`.
fn parts(path: &[u8]) -> VecDeque<Vec<u8>> {
    names(path)
        .filter(|&name| name != b".")
        .map(<[u8]>::to_vec)
        .collect()
}

/// Returns what the error holds beyond its message, when it is one about rights from here.
fn denied(error: &io::Error) -> Option<&Denied> {
    error.get_ref()?.downcast_ref()
}
