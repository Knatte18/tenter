//! Gathers many paths into the few folders that a person would name, and knows the folders that are too wide for that.

use std::collections::{BTreeMap, BTreeSet};

use crate::list::is_covered;
use crate::look_up::{name_of, parent};

/// How many things a folder must have in use before it stands for them all.
const ENOUGH: usize = 3;

/// The folder with the programs of the system and what they need.
const SYSTEM_FOLDER: &[u8] = b"/usr";

/// The folders of the system that many programs share.
const SHARED_IN_SYSTEM: [&[u8]; 19] = [
    b"/usr",
    b"/usr/bin",
    b"/usr/games",
    b"/usr/lib",
    b"/usr/lib32",
    b"/usr/lib64",
    b"/usr/libexec",
    b"/usr/libx32",
    b"/usr/local",
    b"/usr/local/bin",
    b"/usr/local/etc",
    b"/usr/local/lib",
    b"/usr/local/lib64",
    b"/usr/local/libexec",
    b"/usr/local/sbin",
    b"/usr/local/share",
    b"/usr/local/src",
    b"/usr/sbin",
    b"/usr/share",
];

/// What stands in the name of a folder that holds the libraries of one kind of processor.
const LIBRARIES_PART: &[u8] = b"-linux-gnu";

/// The folders in the home folder that many programs share, as paths there.
const SHARED_IN_HOME: [&[u8]; 9] = [
    b".cache",
    b".config",
    b".local",
    b".local/bin",
    b".local/lib",
    b".local/lib64",
    b".local/share",
    b".local/state",
    b".var",
];

/// The names of folders whose content a program can make again.
const CACHE_NAMES: [&[u8]; 6] = [
    b".cache",
    b".caches",
    b"Cache",
    b"__pycache__",
    b"_cache",
    b"cache",
];

/// Reports whether many programs share the folder, or it lies right below the top folder, or is that one.
/// `in_home` is the same path seen from the home folder, when it lies there.
pub fn is_shared(folder: &[u8], in_home: Option<&[u8]>) -> bool {
    let holds_libraries = || {
        let mut parts = name_of(folder).windows(LIBRARIES_PART.len());
        is_covered(folder, SYSTEM_FOLDER) && parts.any(|part| part == LIBRARIES_PART)
    };
    parent(folder) == b"/"
        || SHARED_IN_SYSTEM.contains(&folder)
        || holds_libraries()
        || in_home.is_some_and(|path| SHARED_IN_HOME.contains(&path))
}

/// Returns the folder that stands for the path when that lies in the folder with the programs of the system:
/// the first one on the way there that not all programs share. Any other path is returned as it is.
pub fn in_system_folder(path: &[u8]) -> &[u8] {
    if !is_covered(path, SYSTEM_FOLDER) {
        return path;
    }
    folders_to(path)
        .find(|folder| is_covered(folder, SYSTEM_FOLDER) && !is_shared(folder, None))
        .unwrap_or(path)
}

/// Returns the folder around the path, or the path itself, that holds only what a program can make again.
/// `is_marked` reports whether a folder has the file that marks it as such.
pub fn cache_around<'a>(path: &'a [u8], is_marked: &dyn Fn(&[u8]) -> bool) -> Option<&'a [u8]> {
    let mut folders = folders_to(path).peekable();
    while let Some(folder) = folders.next() {
        if is_marked(folder) {
            return Some(folder);
        }
        if name_of(folder) == b".cache" {
            // Each program has a folder of its own in it.
            return folders.next();
        }
        if CACHE_NAMES.contains(&name_of(folder)) {
            return Some(folder);
        }
    }
    None
}

/// Returns each path on the way to the full path, the path itself last, and without the top folder.
fn folders_to(path: &[u8]) -> impl Iterator<Item = &[u8]> {
    let ends = (1..=path.len()).filter(|&end| end == path.len() || path[end] == b'/');
    ends.map(|end| &path[..end])
}

/// Returns the fewest paths that cover all of the full paths.
/// A folder with enough of them in it takes their place when `accepts` is true for it.
pub fn gathered(paths: &BTreeSet<Vec<u8>>, accepts: &dyn Fn(&[u8]) -> bool) -> BTreeSet<Vec<u8>> {
    let mut kept = BTreeSet::new();
    // Each is a folder with the paths that lie there, or the folder itself.
    let mut left = vec![(b"/".as_slice(), paths.iter().map(Vec::as_slice).collect())];
    while let Some((folder, paths)) = left.pop() {
        let paths: Vec<&[u8]> = paths;
        if paths.contains(&folder) {
            kept.insert(folder.to_vec());
            continue;
        }
        let mut branches: BTreeMap<&[u8], Vec<&[u8]>> = BTreeMap::new();
        for path in paths {
            branches.entry(branch(path, folder)).or_default().push(path);
        }
        if branches.len() >= ENOUGH && accepts(folder) {
            kept.insert(folder.to_vec());
        } else {
            left.extend(branches);
        }
    }
    kept
}

/// Returns the path of what lies right in the folder and is or holds the path. The path must lie in the folder.
fn branch<'a>(path: &'a [u8], folder: &[u8]) -> &'a [u8] {
    let start = if folder == b"/" { 1 } else { folder.len() + 1 };
    let length = path[start..].iter().position(|&byte| byte == b'/');
    length.map_or(path, |length| &path[..start + length])
}
