//! Finds the protected names that came into being in a tent, and that may start a program outside,
//! and the links made there that lead out of it.

use std::collections::HashSet;
use std::ffi::OsString;
use std::fs::{self, DirEntry, FileType};
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};

use rustix::process::geteuid;

use super::held::is_tenters_own;
use super::links_out::{LinksIn, describe, links_out};
use crate::finished::{Kind, LinkOut, List};
use crate::policy;

/// What a search for made names found, each sorted by path.
#[derive(Default)]
pub struct Made {
    pub names: Vec<PathBuf>,
    /// The links that lead out of what the list opens.
    pub links: Vec<LinkOut>,
    /// The folders that could not be searched to the end, as when a program in the tent took away the right.
    pub unsearched: Vec<PathBuf>,
}

/// Returns what the user must know about the protected names that were made since the list was, one text for each,
/// about the links that lead out, and about each folder that could not be searched. A text can hold any bytes.
pub fn describe_made_names(list: &List) -> Vec<Vec<u8>> {
    const IS_MADE: &[u8] =
        b" was not there when the tent started, and can start a program outside: look at it first";
    const IS_UNSEARCHED: &[u8] =
        b" cannot be searched, so tenter does not know whether a name it protects was made there";
    const ARE_MADE: &[u8] =
        b"links that lead out of what the tent opened were made or changed while it ran";
    let Made {
        names,
        links,
        unsearched,
    } = find_made_names(list);
    let about = |path: &PathBuf, words| [path.as_os_str().as_bytes(), words].concat();
    let names = names.iter().map(|path| about(path, IS_MADE));
    let unsearched = unsearched.iter().map(|path| about(path, IS_UNSEARCHED));
    names
        .chain(describe(ARE_MADE, &links))
        .chain(unsearched)
        .collect()
}

/// Goes through the folders that the list opens for writing, as they are now, but not through its caches.
/// It returns the protected names there that were not there when the list was made, and does not look for more in those.
/// It passes over the empty folders that tenter made to hold such a name, whichever tent they were made for.
/// It also returns the links that lead out and that did not lead there when the list was made,
/// but none for a list that does not tell which did.
/// A folder opened in a cache that now lies behind a link counts as one that could not be searched.
pub fn find_made_names(list: &List) -> Made {
    let of_kind = |kind| list.places.iter().filter(move |place| place.kind == kind);
    let closed: HashSet<&Path> = of_kind(Kind::ClosedFolder)
        .map(|place| place.path.as_path())
        .collect();
    let caches: HashSet<&Path> = list.caches.iter().map(|p| p.as_path()).collect();
    // A place that was missing at the start is not passed over: a program outside can have taken the lock away.
    let to_make = list.folders_to_make.iter();
    let held: HashSet<&Path> = to_make
        .filter(|folder| folder.decider.is_none())
        .map(|folder| folder.path.as_path())
        .collect();
    let places = list.places.iter().map(|place| place.path.as_path());
    let places = places.filter(|path| !held.contains(path));
    let mut search = Search {
        passed_over: places.chain(caches.iter().copied()).collect(),
        known: list.protected_names.iter().map(|p| p.as_path()).collect(),
        policy_folders: list.policy_folders.iter().map(|p| p.as_path()).collect(),
        waiting: Vec::new(),
        links: Vec::new(),
        made: Made::default(),
    };
    let writable = of_kind(Kind::Write).map(|place| place.path.as_path());
    let writable = writable.filter(|path| !caches.contains(path));
    let in_caches = list.opened_in_caches.iter().map(|p| p.as_path());
    let regions = writable
        .map(|path| (path, false))
        .chain(in_caches.map(|path| (path, true)));
    for (region, is_in_cache) in regions {
        match fs::symlink_metadata(region) {
            // A region had no link on its way when the list was made, so a program in the tent has put this one there.
            Ok(about)
                if about.is_symlink()
                    || is_in_cache && fs::canonicalize(region).is_ok_and(|real| real != region) =>
            {
                search.made.unsearched.push(region.to_owned());
            }
            Ok(about) if about.is_dir() => search.waiting.push(Folder {
                path: region.to_owned(),
                is_in_policy_folder: search.is_in_policy_folder(region, &closed),
            }),
            Ok(_) => {}
            Err(error) if is_out_of_reach(&error, region) => {}
            Err(_) => search.made.unsearched.push(region.to_owned()),
        }
    }
    // A program in a tent can make folders so deep that a call for each level would use up the stack.
    while let Some(folder) = search.waiting.pop() {
        search.go_through(&folder);
    }
    if list.knows_links_out() {
        search.made.links = links_out(list, &search.links);
        search
            .made
            .links
            .retain(|link| list.links_out.binary_search(link).is_err());
    }
    search.made.names.sort();
    search.made.unsearched.sort();
    search.made
}

/// A folder that is to be searched.
struct Folder {
    path: PathBuf,
    /// Whether the policy itself opens the folder, and not only a pack.
    is_in_policy_folder: bool,
}

/// A search through what a list opens for writing.
struct Search<'a> {
    /// The places and the caches of the list, which are not gone into from the folder around them.
    /// The places that hold a missing protected folder are left out.
    passed_over: HashSet<&'a Path>,
    /// The protected names that were there when the list was made.
    known: HashSet<&'a Path>,
    policy_folders: HashSet<&'a Path>,
    waiting: Vec<Folder>,
    /// Every link in the folders that were gone through.
    links: Vec<LinksIn>,
    made: Made,
}

impl Search<'_> {
    /// Reports whether the policy itself opens the folder, or one around it with nothing closed on the way.
    fn is_in_policy_folder(&self, folder: &Path, closed: &HashSet<&Path>) -> bool {
        let mut decided = folder.ancestors().filter_map(|around| {
            let is_opened = self.policy_folders.contains(around);
            (is_opened || closed.contains(around)).then_some(is_opened)
        });
        decided.next().unwrap_or(false)
    }

    /// Notes the made names and the links in the folder, and the folders in it that are to be searched.
    /// It passes over a folder that is gone, and one of another user's that is closed to this one:
    /// no program in a tent can open that one either.
    fn go_through(&mut self, folder: &Folder) {
        let entries = match fs::read_dir(&folder.path) {
            Ok(entries) => entries,
            Err(error) if is_out_of_reach(&error, &folder.path) => return,
            Err(_) => {
                self.made.unsearched.push(folder.path.clone());
                return;
            }
        };
        let mut is_whole = true;
        let mut links = Vec::new();
        for entry in entries {
            match entry.and_then(|entry| name_and_kind(&entry)) {
                Ok((name, kind)) => {
                    if kind.is_symlink() {
                        links.push(name.as_bytes().to_vec());
                    }
                    self.look_at(folder, name, kind.is_dir());
                }
                Err(_) => is_whole = false,
            }
        }
        if !links.is_empty() {
            self.links.push(LinksIn {
                folder: folder.path.as_os_str().as_bytes().to_vec(),
                names: links,
            });
        }
        if !is_whole {
            self.made.unsearched.push(folder.path.clone());
        }
    }

    /// Notes what lies in the folder under the name when it is a made name, or a folder to be searched.
    fn look_at(&mut self, folder: &Folder, name: OsString, is_folder: bool) {
        let is_guarded = is_guarded(name.as_bytes(), folder.is_in_policy_folder);
        // Most names are those of ordinary files, and putting a path together for each takes most of the time.
        if !is_guarded && !is_folder {
            return;
        }
        let path = folder.path.join(name);
        if self.passed_over.contains(path.as_path())
            || is_guarded && is_tenters_own(path.as_os_str().as_bytes())
        {
            return;
        }
        if is_guarded && !self.known.contains(path.as_path()) {
            self.made.names.push(path);
        } else if is_folder {
            self.waiting.push(Folder {
                is_in_policy_folder: folder.is_in_policy_folder
                    || self.policy_folders.contains(path.as_path()),
                path,
            });
        }
    }
}

/// Returns the name and the kind of what the entry stands for.
fn name_and_kind(entry: &DirEntry) -> io::Result<(OsString, FileType)> {
    Ok((entry.file_name(), entry.file_type()?))
}

/// Reports whether tenter protects the name in a folder that the policy opens, or that only a pack does.
pub fn is_guarded(name: &[u8], is_in_policy_folder: bool) -> bool {
    matches!(name, b".git" | b"_tenter") || is_in_policy_folder && policy::is_protected(name)
}

/// Reports whether the error means that the folder is gone, or that another user's folder closes it to this one.
pub fn is_out_of_reach(error: &io::Error, folder: &Path) -> bool {
    match error.kind() {
        ErrorKind::NotFound => true,
        // Whoever owns a folder can change its rights.
        ErrorKind::PermissionDenied => fs::symlink_metadata(folder)
            // When the folder cannot be looked at, the one around it is what closes it.
            .or_else(|_| fs::symlink_metadata(folder.parent().unwrap_or(folder)))
            .is_ok_and(|about| about.uid() != geteuid().as_raw()),
        _ => false,
    }
}
