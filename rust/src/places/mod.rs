//! The mounts of the places of a list, the folders held in place, the covers over sockets outside,
//! and the check that each mount landed where it should.

mod check;
mod covers;
mod sockets;

use std::collections::{BTreeMap, BTreeSet, HashMap};

use rustix::process::Pid;

use crate::list::{FullPath, Kind, List, Place};
use crate::refusal::Refusal;
use crate::tent::{Plan, open};
pub use check::{Checks, facts_of};
pub use covers::sockets_outside;

/// Plans the mounts of the places of the list, each folder before what lies in it, and the covers over sockets outside.
/// It leaves out the place of git, and records the check of each mount.
/// It returns the arguments that make closed and empty folders read-only,
/// which go into the plan after everything that lies in them.
pub fn add_mounts(list: &List, plan: &mut Plan) -> Result<Vec<Vec<u8>>, Refusal> {
    let covered = covers::covered_sockets(list)?;
    let git = list.git.as_ref().map(FullPath::as_bytes);
    // A list can name a socket by itself, and the cover then stands in its place.
    let is_mounted = |place: &&Place| {
        let path = place.path.as_bytes();
        git != Some(path) && !covered.contains(path)
    };
    let places: Vec<&Place> = list.finished.places.iter().filter(is_mounted).collect();
    let mut held = folders_to_hold(&places, git);
    let mut sealed = Vec::new();
    for place in places {
        let folders = held.remove(place.path.as_bytes()).unwrap_or_default();
        add_place(list, place, &folders, plan, &mut sealed)?;
    }
    // They come last, so that no mount of a folder hides one of them.
    covers::add_covers(&covered, plan)?;
    Ok(sealed)
}

/// Returns an error when a mount of the tent did not land where it should.
/// `first_process` is the tent's first process, which must be waiting for its start message.
pub fn check_mounts(checks: Checks, first_process: Pid) -> Result<(), Refusal> {
    checks.run(first_process)
}

/// Plans the mount or mounts of one place, and records the check of each.
/// `held` has the folders to hold in a place that is open for writing.
fn add_place(
    list: &List,
    place: &Place,
    held: &BTreeSet<&[u8]>,
    plan: &mut Plan,
    sealed: &mut Vec<Vec<u8>>,
) -> Result<(), Refusal> {
    let path = place.path.as_bytes();
    match &place.kind {
        Kind::Read | Kind::Locked | Kind::Sockets => {
            let from = open::place(source_of(place))?;
            plan.mount(b"--ro-bind-fd", &from, path)?;
            let facts = facts_of(&from, path)?;
            plan.checks_mut().add_mount(path, facts, true);
        }
        Kind::Write => mount_writable(place, held, plan)?,
        Kind::Link(target) => plan.add(&[b"--symlink", target.as_bytes(), path]),
        Kind::ClosedFolder => {
            // A path to something open in the folder works only when the folder can be passed through.
            let rights = if has_open_place_below(list, &place.path) {
                0o111
            } else {
                0
            };
            add_empty_folder(path, rights, plan, sealed);
        }
        Kind::EmptyFolder => add_empty_folder(path, 0o755, plan, sealed),
        Kind::ClosedFile => {
            let number = plan.pass(open::content(b"")?)?;
            plan.add(&[
                b"--perms",
                b"0000",
                b"--ro-bind-data",
                number.as_bytes(),
                path,
            ]);
            plan.checks_mut().add_closed_file(path);
        }
        Kind::PutIn(content) => put_in(list, path, content.as_bytes(), plan)?,
    }
    Ok(())
}

/// Plans an empty folder in memory at `path`, and adds the arguments that make it read-only to `sealed`.
fn add_empty_folder(path: &[u8], rights: u16, plan: &mut Plan, sealed: &mut Vec<Vec<u8>>) {
    let text = format!("{rights:04o}");
    plan.add(&[b"--perms", text.as_bytes(), b"--tmpfs", path]);
    sealed.extend([b"--remount-ro".to_vec(), path.to_vec()]);
    plan.checks_mut().add_closed_folder(path, rights);
}

/// Returns the path outside of what lies in the place.
fn source_of(place: &Place) -> &[u8] {
    place.source.as_ref().unwrap_or(&place.path).as_bytes()
}

/// Plans the mount of the place, so that it can be read and changed, and holds the folders in `held` in place.
/// Linux moves no folder that something is mounted on, also when another mount hides that one.
/// So each held folder is mounted on itself, under the mount that is written through.
fn mount_writable(place: &Place, held: &BTreeSet<&[u8]>, plan: &mut Plan) -> Result<(), Refusal> {
    let path = place.path.as_bytes();
    let from = open::place(source_of(place))?;
    let facts = facts_of(&from, path)?;
    if !held.is_empty() {
        // Without this mount, those in held would lie on folders in the tent's memory and not on the real ones.
        plan.mount(b"--ro-bind-fd", &from, path)?;
        plan.checks_mut().add_hidden(path, &facts, true);
        for folder in held {
            let itself = open::place(folder)?;
            plan.mount(b"--bind-fd", &itself, folder)?;
            let facts = facts_of(&itself, folder)?;
            plan.checks_mut().add_hidden(folder, &facts, false);
        }
    }
    plan.mount(b"--bind-fd", &from, path)?;
    plan.checks_mut().add_mount(path, facts, false);
    Ok(())
}

/// Plans a file with `content` at `path`, as a copy that the tent holds of its own.
fn put_in(list: &List, path: &[u8], content: &[u8], plan: &mut Plan) -> Result<(), Refusal> {
    let around = decide(list, parent(path));
    let option: &[u8] = match around.map(|around| &around.kind) {
        // The folder's name lies on the real disk, so it can become a link after the folder is closed.
        // With --file, bwrap would then write through the link in a real file.
        Some(Kind::ClosedFolder) => {
            plan.checks_mut().add_sealed_copy(path);
            b"--ro-bind-data"
        }
        // With --file, bwrap would write in the real file.
        Some(kind) if kind.is_readable() => {
            let outside = around.map_or_else(|| path.to_vec(), |around| outside(around, path));
            let real = facts_of(&open::place(&outside)?, path)?;
            plan.checks_mut().add_copy(path, real);
            b"--bind-data"
        }
        _ => b"--file",
    };
    let number = plan.pass(open::content(content)?)?;
    plan.add(&[b"--perms", b"0600", option, number.as_bytes(), path]);
    Ok(())
}

/// Returns the path outside of what lies at `path`, which the place `around` covers.
fn outside(around: &Place, path: &[u8]) -> Vec<u8> {
    let below = path.strip_prefix(around.path.as_bytes());
    let below = below.expect("a place covers what lies in it");
    [source_of(around), below].concat()
}

/// Returns, for each of `places` that is open for writing, the folders between it and what is mounted right inside it.
/// The file that gets the git shim is mounted too. A folder comes before those that lie in it.
/// A moved place has none: only an agent would rename such a folder, and none runs where it is.
fn folders_to_hold<'a>(
    places: &[&'a Place],
    git: Option<&'a [u8]>,
) -> HashMap<&'a [u8], BTreeSet<&'a [u8]>> {
    let by_path: HashMap<&[u8], &Place> = places
        .iter()
        .map(|place| (place.path.as_bytes(), *place))
        .collect();
    let mut held: HashMap<&[u8], BTreeSet<&[u8]>> = HashMap::new();
    for &inner in by_path.keys().chain(&git) {
        let mut between = Vec::new();
        let mut folder = parent(inner);
        while folder != b"/" && !by_path.contains_key(folder) {
            between.push(folder);
            folder = parent(folder);
        }
        let around = by_path.get(folder);
        if around.is_some_and(|one| matches!(one.kind, Kind::Write) && one.source.is_none()) {
            held.entry(folder).or_default().extend(between);
        }
    }
    held
}

/// Reports whether something that is not closed lies below the folder.
fn has_open_place_below(list: &List, folder: &FullPath) -> bool {
    list.finished.places.iter().any(|Place { path, kind, .. }| {
        path.as_bytes() != folder.as_bytes()
            && !matches!(kind, Kind::ClosedFolder | Kind::ClosedFile)
            && folder.covers(path.as_bytes())
    })
}

/// Returns the place of the list that decides for a looked-up `path`, and `None` when none does.
pub fn decide<'a>(list: &'a List, path: &[u8]) -> Option<&'a Place> {
    // A folder comes before what lies in it, so the last one is the nearest.
    let mut places = list.finished.places.iter();
    places.rfind(|place| place.path.covers(path))
}

/// Returns the folder that the most places of the list lie right in, and how many do.
/// Of several such folders it is the first by path, and without any place it is the top folder.
pub fn fullest_folder(list: &List) -> (&[u8], usize) {
    let mut counts: BTreeMap<&[u8], usize> = BTreeMap::new();
    for place in &list.finished.places {
        *counts.entry(parent(place.path.as_bytes())).or_default() += 1;
    }
    let fullest = counts.into_iter().rev().max_by_key(|&(_, count)| count);
    fullest.unwrap_or((b"/", 0))
}

/// Returns the folder that the full path `path` lies in. The top folder lies in itself.
fn parent(path: &[u8]) -> &[u8] {
    match path.iter().rposition(|&byte| byte == b'/') {
        Some(0) | None => b"/",
        Some(at) => &path[..at],
    }
}
