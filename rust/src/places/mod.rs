//! The kinds of place that close, lock, put in, empty or open sockets, the folders held in place, the covers over
//! sockets outside, and the check that each mount landed where it should.

mod check;
mod sockets;

use std::collections::{HashMap, HashSet};
use std::ffi::OsStr;
use std::io;
use std::os::fd::AsFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::FileTypeExt;

use rustix::fs::{CWD, Mode, OFlags, ResolveFlags, openat2};
use rustix::io::Errno;
use rustix::process::Pid;

use crate::escape;
use crate::list::{Kind, List, Place};
use crate::refusal::Refusal;
use crate::tent::{Plan, open};
pub use check::Checks;
use check::facts_of;

/// The bits of a file's mode that mark a folder and a plain file.
const FOLDER: u16 = 0o040000;
const PLAIN: u16 = 0o100000;

/// The covers over the sockets outside that the list shows and does not open.
pub struct Covers {
    /// The looked-up paths of the covered sockets, which are not mounted as places.
    pub paths: Vec<Vec<u8>>,
    /// The arguments that cover them, which go into the plan after the mounts of the places,
    /// so that no mount of a folder hides a cover.
    pub arguments: Vec<Vec<u8>>,
}

/// Plans the covers over the sockets outside that the list shows and does not open.
pub fn plan_covers(list: &List, plan: &mut Plan) -> Result<Covers, Refusal> {
    let covered = covered_sockets(list)?;
    let mut paths = Vec::new();
    let mut arguments = Vec::new();
    if covered.is_empty() {
        return Ok(Covers { paths, arguments });
    }
    // A single open /dev/null stands over every covered socket, as git lays it over a device.
    let nothing = open::place(b"/dev/null")?;
    let number = plan.pass(nothing)?;
    for path in covered {
        let held = match openat2(
            CWD,
            &path[..],
            OFlags::PATH | OFlags::CLOEXEC,
            Mode::empty(),
            ResolveFlags::NO_SYMLINKS,
        ) {
            Ok(held) => held,
            // A socket gone while the tent was made needs no cover, but its path stays among the covered paths
            // so that nothing is mounted over the gone socket.
            Err(Errno::NOENT | Errno::NOTDIR) => {
                paths.push(path);
                continue;
            }
            Err(error) => {
                let shown = escape::text(&path);
                return Err(Refusal::because(
                    &format!("the socket {shown} cannot be held"),
                    io::Error::from(error),
                ));
            }
        };
        let facts = facts_of(held.as_fd(), &path)?;
        arguments.push(b"--ro-bind-fd".to_vec());
        arguments.push(number.clone().into_bytes());
        arguments.push(path.clone());
        plan.checks_mut().add_cover(&path, held, facts);
        paths.push(path);
    }
    Ok(Covers { paths, arguments })
}

/// Plans the mounts of the places of the list, each folder before what lies in it, and leaves out those in `covered`.
/// It records the check of each mount, and returns the arguments that seal closed and empty folders read-only,
/// which go into the plan after everything that lies in them is mounted.
pub fn plan_places(
    list: &List,
    plan: &mut Plan,
    covered: &[Vec<u8>],
) -> Result<Vec<Vec<u8>>, Refusal> {
    let held = folders_to_hold(list);
    let mut sealed = Vec::new();
    for place in &list.places {
        let path = place.path.as_bytes();
        if covered.iter().any(|one| one.as_slice() == path) {
            continue;
        }
        add_place(list, place, plan, held.get(path), &mut sealed)?;
    }
    Ok(sealed)
}

/// Returns an error when a mount of the tent did not land where it should.
/// `first_process` is the tent's first process, which must be waiting for its start message.
pub fn check_mounts(checks: &Checks, first_process: Pid) -> Result<(), Refusal> {
    checks.run(first_process)
}

/// Plans the mount or mounts of one place, and records its check.
fn add_place(
    list: &List,
    place: &Place,
    plan: &mut Plan,
    held: Option<&Vec<Vec<u8>>>,
    sealed: &mut Vec<Vec<u8>>,
) -> Result<(), Refusal> {
    let path = place.path.as_bytes();
    match &place.kind {
        Kind::Read | Kind::Locked | Kind::Sockets => mount_readable(plan, path)?,
        Kind::Write => mount_writable(plan, path, held)?,
        Kind::Link(target) => plan.add(&[b"--symlink", target.as_bytes(), path]),
        Kind::ClosedFolder => {
            // A path to something open in the folder works only when the folder can be passed through.
            let rights: u16 = if has_open_place_below(list, path) {
                0o111
            } else {
                0
            };
            let text = format!("{rights:04o}");
            plan.add(&[b"--perms", text.as_bytes(), b"--tmpfs", path]);
            seal(sealed, path);
            plan.checks_mut().add_closed(path, FOLDER | rights);
        }
        Kind::EmptyFolder => {
            plan.add(&[b"--perms", b"0755", b"--tmpfs", path]);
            seal(sealed, path);
            plan.checks_mut().add_closed(path, FOLDER | 0o755);
        }
        Kind::ClosedFile => {
            let empty = open::content(b"")?;
            plan.add(&[b"--perms", b"0000"]);
            let number = plan.pass(empty)?;
            plan.add(&[b"--ro-bind-data", number.as_bytes(), path]);
            plan.checks_mut().add_closed(path, PLAIN);
        }
        Kind::PutIn(content) => put_in(list, path, content.as_bytes(), plan)?,
    }
    Ok(())
}

/// Mounts over `path` what lies there, so that it can be read and not changed, and records the check.
fn mount_readable(plan: &mut Plan, path: &[u8]) -> Result<(), Refusal> {
    let from = open::place(path)?;
    let facts = facts_of(from.as_fd(), path)?;
    let number = plan.pass(from)?;
    plan.add(&[b"--ro-bind-fd", number.as_bytes(), path]);
    plan.checks_mut().add_mount(path, facts, true);
    Ok(())
}

/// Mounts over `path` what lies there, so that it can be read and changed, and holds the folders in `held` in place.
/// Linux moves no folder that something is mounted on, so each held folder is mounted on itself under a cover
/// through which the writing goes. It records the check of each.
fn mount_writable(
    plan: &mut Plan,
    path: &[u8],
    held: Option<&Vec<Vec<u8>>>,
) -> Result<(), Refusal> {
    let from = open::place(path)?;
    let facts = facts_of(from.as_fd(), path)?;
    let number = plan.pass(from)?;
    if let Some(folders) = held.filter(|folders| !folders.is_empty()) {
        // Without this cover, those in folders would lie on folders in the tent's memory and not on the real ones.
        plan.add(&[b"--ro-bind-fd", number.as_bytes(), path]);
        plan.checks_mut().add_hidden(&facts, path, true);
        for folder in folders {
            let itself = open::place(folder)?;
            let held_facts = facts_of(itself.as_fd(), folder)?;
            let held_number = plan.pass(itself)?;
            plan.add(&[b"--bind-fd", held_number.as_bytes(), folder]);
            plan.checks_mut().add_hidden(&held_facts, folder, false);
        }
    }
    plan.add(&[b"--bind-fd", number.as_bytes(), path]);
    plan.checks_mut().add_mount(path, facts, false);
    Ok(())
}

/// Puts a ready-made file with `content` at `path`, as a copy that the tent holds of its own, and records the check.
fn put_in(list: &List, path: &[u8], content: &[u8], plan: &mut Plan) -> Result<(), Refusal> {
    let mut option: &[u8] = b"--file";
    match decide(list, parent(path)) {
        // The folder's name lies on the real disk, so with --file bwrap could write through a link that came there.
        Some(around) if matches!(around.kind, Kind::ClosedFolder) => {
            option = b"--ro-bind-data";
            plan.checks_mut().add_sealed_copy(path);
        }
        // With --file bwrap would write in the real file, so the copy is bound over it instead.
        Some(around) if around.kind.is_readable() => {
            option = b"--bind-data";
            let real = open::place(path)?;
            let real_facts = facts_of(real.as_fd(), path)?;
            plan.checks_mut().add_copy(path, real_facts);
        }
        _ => {}
    }
    let file = open::content(content)?;
    plan.add(&[b"--perms", b"0600"]);
    let number = plan.pass(file)?;
    plan.add(&[option, number.as_bytes(), path]);
    Ok(())
}

/// Adds to `sealed` the arguments that make the folder at `path` read-only once what lies in it is mounted.
fn seal(sealed: &mut Vec<Vec<u8>>, path: &[u8]) {
    sealed.push(b"--remount-ro".to_vec());
    sealed.push(path.to_vec());
}

/// Returns the looked-up paths of the sockets that the tent must cover, sorted and each once.
/// They are those that lie there now, in a folder the list opens for reading, and that no sockets place opens.
fn covered_sockets(list: &List) -> Result<Vec<Vec<u8>>, Refusal> {
    let content = std::fs::read("/proc/net/unix")
        .map_err(|error| Refusal::because("the sockets of the machine cannot be read", error))?;
    let mut covered = Vec::new();
    for path in sockets::bound_paths(&content) {
        // Line it up with the list's looked-up places; what this user cannot look up, no program in a tent can reach.
        let Ok(real) = std::fs::canonicalize(OsStr::from_bytes(&path)) else {
            continue;
        };
        let real = real.as_os_str().as_bytes();
        if !shows(list, real) || opens_sockets(list, real) {
            continue;
        }
        if std::fs::symlink_metadata(OsStr::from_bytes(real))
            .is_ok_and(|info| info.file_type().is_socket())
        {
            covered.push(real.to_vec());
        }
    }
    covered.sort_unstable();
    covered.dedup();
    Ok(covered)
}

/// Returns, for each place open for writing, the folders between it and the places right inside it, each held once.
/// The file that gets the git shim counts as a place too, so a folder above it is held as well.
fn folders_to_hold(list: &List) -> HashMap<Vec<u8>, Vec<Vec<u8>>> {
    let mut places: Vec<(&[u8], bool)> = list
        .places
        .iter()
        .map(|place| (place.path.as_bytes(), matches!(place.kind, Kind::Write)))
        .collect();
    if let Some(git) = &list.git {
        let git = git.as_bytes();
        if !list.places.iter().any(|place| place.path.as_bytes() == git) {
            places.push((git, false));
        }
    }
    places.sort_by(|a, b| parts(a.0).cmp(parts(b.0)));
    let mut held: HashMap<Vec<u8>, Vec<Vec<u8>>> = HashMap::new();
    let mut known: HashSet<Vec<u8>> = HashSet::new();
    let mut around: Vec<(&[u8], bool)> = Vec::new();
    for &(path, is_write) in &places {
        while around
            .last()
            .is_some_and(|&(last, _)| !path_covers(last, path))
        {
            around.pop();
        }
        if let Some(&(region, true)) = around.last() {
            let mut folder = parent(path);
            while folder != region && !known.contains(folder) {
                known.insert(folder.to_vec());
                held.entry(region.to_vec())
                    .or_default()
                    .push(folder.to_vec());
                folder = parent(folder);
            }
        }
        around.push((path, is_write));
    }
    for folders in held.values_mut() {
        folders.sort_by(|a, b| parts(a).cmp(parts(b)));
    }
    held
}

/// Reports whether something that is not closed lies below the folder at `path`.
fn has_open_place_below(list: &List, path: &[u8]) -> bool {
    list.places.iter().any(|place| {
        place.path.as_bytes() != path
            && !matches!(place.kind, Kind::ClosedFolder | Kind::ClosedFile)
            && path_covers(path, place.path.as_bytes())
    })
}

/// Reports whether the tent holds the real file at a looked-up `path`, so that a program could read it.
fn shows(list: &List, path: &[u8]) -> bool {
    matches!(
        decide(list, path).map(|place| &place.kind),
        Some(Kind::Read | Kind::Write | Kind::Locked)
    )
}

/// Reports whether a looked-up `path` lies in a sockets place, with nothing closed or open for writing on the way.
fn opens_sockets(list: &List, path: &[u8]) -> bool {
    let mut path = path.to_vec();
    loop {
        let Some(around) = decide(list, &path) else {
            return false;
        };
        match &around.kind {
            Kind::Sockets => return true,
            Kind::Write => return false,
            kind if !kind.is_readable() => return false,
            _ => {}
        }
        if around.path.as_bytes() == b"/" {
            return false;
        }
        path = parent(around.path.as_bytes()).to_vec();
    }
}

/// Returns the place of the list that decides for a looked-up `path`, and `None` when none does.
fn decide<'a>(list: &'a List, path: &[u8]) -> Option<&'a Place> {
    list.places
        .iter()
        .filter(|place| place.path.covers(path))
        .max_by_key(|place| place.path.as_bytes().len())
}

/// Reports whether the full path `inner` is the full path `outer` or lies in it.
fn path_covers(outer: &[u8], inner: &[u8]) -> bool {
    let above = outer.strip_suffix(b"/").unwrap_or(outer);
    inner == outer
        || inner
            .strip_prefix(above)
            .is_some_and(|rest| rest.starts_with(b"/"))
}

/// Returns the folder that the full path `path` lies in. The top folder lies in itself.
fn parent(path: &[u8]) -> &[u8] {
    match path.iter().rposition(|&byte| byte == b'/') {
        Some(0) | None => b"/",
        Some(at) => &path[..at],
    }
}

/// Returns the names of a full path between the slashes. The top folder has one, which is empty.
fn parts(path: &[u8]) -> impl Iterator<Item = &[u8]> {
    path.strip_prefix(b"/")
        .unwrap_or(path)
        .split(|&byte| byte == b'/')
}
