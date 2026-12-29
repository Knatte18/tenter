//! Finds each `.git` that a tent can see in a folder, new or not.

use std::collections::HashMap;
use std::fs;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use crate::finished::{Kind, List};
use crate::look_up::{as_path, join, name_of, parent, read_folder};

/// The name of the file or folder that makes a folder a checkout.
const GIT_NAME: &[u8] = b".git";

/// Goes through what a list opens in one folder.
struct Search<'a> {
    /// The kind of each place of the list, by its path.
    kinds: HashMap<&'a [u8], Kind>,
    names: Vec<PathBuf>,
}

impl Search<'_> {
    /// Goes through the folder, but not through what is closed in it.
    fn search_below(&mut self, folder: &[u8]) {
        // What lies in a folder that cannot be searched is left out.
        for (name, is_folder) in read_folder(folder).unwrap_or_default() {
            let path = join(folder, &name);
            if name == GIT_NAME {
                self.names.push(as_path(&path).to_path_buf());
                continue;
            }
            let is_closed = self
                .kinds
                .get(path.as_slice())
                .is_some_and(|kind| !kind.is_readable());
            if is_folder && !is_closed {
                self.search_below(&path);
            }
        }
    }
}

/// Returns the path of each `.git` in `folder`, as it is now, that a tent can see, by its finished list in its
/// JSON form. Those that were there when the list was made are among them.
/// It does not look for more in those, and leaves out what lies in a folder that cannot be searched.
/// The path of `folder` must be looked up, and the list must open it.
pub fn git_names(list: &[u8], folder: &Path) -> Result<Vec<PathBuf>, Vec<u8>> {
    let list = super::read_list(list)?;
    Ok(names_in(&list, folder.as_os_str().as_bytes()))
}

/// Does what `git_names` does, with a list that is read already.
pub(crate) fn names_in(list: &List, folder: &[u8]) -> Vec<PathBuf> {
    let places = list.places.iter();
    let mut search = Search {
        kinds: places
            .map(|place| (place.path.as_bytes(), place.kind))
            .collect(),
        names: Vec::new(),
    };
    search.search_below(folder);
    for place in &list.places {
        let path = place.path.as_bytes();
        if path == folder || !place.path.lies_in(folder) || !place.kind.is_readable() {
            continue;
        }
        // The search came to every other open place from the folder around it.
        let above = parent(path);
        let is_searched = list
            .decide(above)
            .is_some_and(|around| around.kind.is_readable());
        let mut below = above[folder.len()..].split(|&byte| byte == b'/');
        if is_searched || below.any(|name| name == GIT_NAME) {
            continue;
        }
        if name_of(path) == GIT_NAME {
            search.names.push(place.path.as_path().to_path_buf());
        } else if fs::symlink_metadata(place.path.as_path()).is_ok_and(|about| about.is_dir()) {
            search.search_below(path);
        }
    }
    search.names
}
