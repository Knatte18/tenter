//! Tells which links lead out of what a finished list opens, and where they lead.

use std::cell::RefCell;
use std::collections::{BTreeMap, BTreeSet, HashSet};

use serde::{Deserialize, Serialize};

use super::{Kind, List};
use crate::list::{FullPath, is_covered};
use crate::look_up::{follow, parent, read_target};

/// The first version of the list that holds the links that led out when it was made.
const FIRST_WITH_LINKS_OUT: u64 = 12;

/// A symbolic link that leads out of what the tent opens.
#[derive(Clone, PartialEq, Eq, PartialOrd, Ord, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct LinkOut {
    pub path: FullPath,
    /// Where the link leads, with every link on the way followed.
    pub leads_to: FullPath,
}

/// Links that count as being there, whatever the disk has at their paths.
#[derive(Default)]
pub struct HeldLinks {
    /// What each of them holds, by its full path.
    pub targets: BTreeMap<Vec<u8>, Vec<u8>>,
    /// The folder in which no link of the disk counts, when there is one.
    pub alone_in: Option<Vec<u8>>,
    /// The full paths at which no link of the disk counts.
    pub gone: BTreeSet<Vec<u8>>,
}

impl HeldLinks {
    /// Returns what the link at the path holds, when one counts there. `on_disk` tells what the disk has.
    fn target_at(
        &self,
        path: &[u8],
        on_disk: impl FnOnce(&[u8]) -> Option<Vec<u8>>,
    ) -> Option<Vec<u8>> {
        if let Some(target) = self.targets.get(path) {
            return Some(target.clone());
        }
        let alone_in = self.alone_in.as_ref();
        if alone_in.is_some_and(|folder| is_covered(path, folder)) || self.gone.contains(path) {
            return None;
        }
        on_disk(path)
    }
}

/// The folders in which a search has looked something up, none of which counts as a link,
/// so that none of them is read again.
/// It holds for one search, since what lies on the disk can change.
#[derive(Default)]
pub(crate) struct PassedFolders(RefCell<HashSet<Vec<u8>>>);

impl PassedFolders {
    /// Returns what the link at the path holds on the disk, when one is there.
    /// The folder around the path must be looked up.
    fn target_at(&self, path: &[u8]) -> Option<Vec<u8>> {
        let mut passed = self.0.borrow_mut();
        if passed.contains(path) {
            return None;
        }
        // The path itself is left out, since most links lead to a file that no other link leads to.
        let around = parent(path);
        if !passed.contains(around) {
            passed.insert(around.to_vec());
        }
        read_lasting_target(path)
    }
}

/// Reports whether what lies at the full path depends on who asks, as it does below `/proc` and `/dev`.
/// Those two folders themselves are the same for every process.
fn depends_on_asker(path: &[u8]) -> bool {
    let mut of_each_process = [b"/proc".as_slice(), b"/dev"].into_iter();
    of_each_process.any(|folder| path != folder && is_covered(path, folder))
}

/// Returns what the link at the path holds, when every process finds the same there.
fn read_lasting_target(path: &[u8]) -> Option<Vec<u8>> {
    if depends_on_asker(path) {
        return None;
    }
    read_target(path)
}

impl List {
    /// Returns where a link in the folder leads when it holds the target, when that is no place that the list opens
    /// for reading or writing. A place that is locked or closed, or where the tent has a file of its own, is none.
    /// The folder must be looked up, and the target must hold no zero byte.
    pub fn way_out(&self, folder: &[u8], target: &[u8], held: &HeldLinks) -> Option<FullPath> {
        self.way_out_by(folder, target, &|path| {
            held.target_at(path, read_lasting_target)
        })
    }

    /// Returns where a link in the folder leads when it holds the target and only the links on the disk count,
    /// when that is no place that the list opens for reading or writing. One `passed` serves the links of one search.
    /// The folder must be looked up, and the target must hold no zero byte.
    pub(crate) fn way_out_on_disk(
        &self,
        folder: &[u8],
        target: &[u8],
        passed: &PassedFolders,
    ) -> Option<FullPath> {
        self.way_out_by(folder, target, &|path| passed.target_at(path))
    }

    /// Returns where the target leads from the folder by the links that `link_at` tells of,
    /// when that is no place that the list opens.
    fn way_out_by(
        &self,
        folder: &[u8],
        target: &[u8],
        link_at: &dyn Fn(&[u8]) -> Option<Vec<u8>>,
    ) -> Option<FullPath> {
        let leads_to = follow(folder, target, link_at, &depends_on_asker)?;
        (!self.opens_place_of(&leads_to)).then(|| {
            FullPath::new(leads_to).expect("a followed path is full and holds no zero byte")
        })
    }

    /// Returns where such a link leads as far as a program in the tent can see,
    /// which takes a link outside for an ordinary folder.
    pub(crate) fn seen_end(
        &self,
        folder: &[u8],
        target: &[u8],
        held: &HeldLinks,
    ) -> Option<Vec<u8>> {
        let seen = |path: &[u8]| self.opens_place_of(path).then(|| read_target(path))?;
        let link_at = |path: &[u8]| held.target_at(path, seen);
        follow(folder, target, &link_at, &depends_on_asker)
    }

    /// Reports whether the tent has what lies at the path outside, and nothing locks it.
    fn opens_place_of(&self, path: &[u8]) -> bool {
        self.decide(path)
            .is_some_and(|place| matches!(place.kind, Kind::Read | Kind::Write | Kind::Sockets))
    }

    /// Reports whether the list tells which links led out when it was made.
    pub fn knows_links_out(&self) -> bool {
        self.version >= FIRST_WITH_LINKS_OUT
    }
}
