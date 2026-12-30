//! Finds the sockets of programs outside that a tent would show and that the list does not open, and covers them.

use std::collections::BTreeSet;
use std::ffi::OsStr;
use std::fs;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::os::unix::fs::FileTypeExt;

use rustix::fs::CWD;

use super::check::{facts_of, is_gone};
use super::{decide, parent, sockets};
use crate::list::{Kind, List};
use crate::refusal::Refusal;
use crate::tent::{Plan, open};

/// Returns the looked-up paths of the sockets that the tent must cover.
/// They are those that lie there now, in what the list opens, and that no sockets place opens.
pub fn covered_sockets(list: &List) -> Result<BTreeSet<Vec<u8>>, Refusal> {
    sockets_outside(|path| shows(list, path) && !opens_sockets(list, path))
}

/// Returns the looked-up paths of the sockets that lie on the machine now, and that `is_wanted` picks by that path.
pub fn sockets_outside(is_wanted: impl Fn(&[u8]) -> bool) -> Result<BTreeSet<Vec<u8>>, Refusal> {
    let content = fs::read("/proc/net/unix")
        .map_err(|error| Refusal::because("the sockets of the machine cannot be read", error))?;
    let mut wanted = BTreeSet::new();
    for listed in sockets::bound_paths(&content) {
        // A socket that is listed by a path that leads nowhere for this user can still lie in an open folder,
        // but nothing tells where.
        let Ok(real) = fs::canonicalize(OsStr::from_bytes(listed)) else {
            continue;
        };
        let is_socket =
            || fs::symlink_metadata(&real).is_ok_and(|info| info.file_type().is_socket());
        if is_wanted(real.as_os_str().as_bytes()) && is_socket() {
            wanted.insert(real.into_os_string().into_vec());
        }
    }
    Ok(wanted)
}

/// Plans a cover over each of the sockets that is still there, and records its check.
pub fn add_covers(sockets: &BTreeSet<Vec<u8>>, plan: &mut Plan) -> Result<(), Refusal> {
    // Git passes over a device as it does over a socket, but takes an empty file for one of the project's.
    let nothing = open::place(b"/dev/null")?;
    for path in sockets {
        let held = match open::without_links(CWD, path) {
            Err(error) if is_gone(error) => continue,
            opened => opened.map_err(|error| open::unopened(path, error))?,
        };
        plan.mount(b"--ro-bind-fd", &nothing, path)?;
        let facts = facts_of(&held, path)?;
        plan.checks_mut().add_cover(path, held, facts);
    }
    Ok(())
}

/// Reports whether the tent holds the real file at a looked-up `path`.
fn shows(list: &List, path: &[u8]) -> bool {
    matches!(
        decide(list, path).map(|place| &place.kind),
        Some(Kind::Read | Kind::Write | Kind::Locked)
    )
}

/// Reports whether a looked-up `path` lies in a sockets place, with nothing closed or open for writing on the way.
fn opens_sockets<'a>(list: &'a List, mut path: &'a [u8]) -> bool {
    while let Some(around) = decide(list, path) {
        match &around.kind {
            Kind::Sockets => return true,
            Kind::Write => return false,
            kind if !kind.is_readable() => return false,
            _ => {}
        }
        if around.path.as_bytes() == b"/" {
            return false;
        }
        path = parent(around.path.as_bytes());
    }
    false
}
