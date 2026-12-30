//! Says whether one path is open in a tent, and what decides it.

use std::collections::BTreeSet;
use std::io;

use super::show::opens_socket;
use super::starting::decider_text;
use crate::finished::{Kind, List, Place};
use crate::list::SYSTEM_LINKS;
use crate::look_up::{as_path, look_up};

/// Returns in one line whether the full path is open in the tent of the list, and what decides it.
/// `covered` holds the sockets that the tent covers.
pub fn explain(list: &List, covered: &BTreeSet<Vec<u8>>, path: &[u8]) -> io::Result<Vec<u8>> {
    let found = look_up(as_path(path))?;
    let mut name = path.to_vec();
    if found.path != path {
        name.extend([b", which leads to ", found.path.as_slice(), b","].concat());
    }
    if !found.exists {
        name.extend(b" does not exist, and");
    }
    let mut links = found.links.iter().map(|link| link.path.as_slice());
    let missing = links.find(|link| !list.has_link(link) && !SYSTEM_LINKS.contains(link));
    if let Some(link) = missing {
        let around = list.decide(link);
        let closed =
            around.filter(|place| matches!(place.kind, Kind::ClosedFolder | Kind::ClosedFile));
        return Ok(match closed {
            Some(place) => decided(&name, place),
            None => [
                &name,
                b" is not in the tent: no line opens the link ".as_slice(),
                link,
            ]
            .concat(),
        });
    }
    if covered.contains(&found.path) {
        let opens = opens_socket(list, &found.path);
        return Ok([&name, b" is a covered socket: ".as_slice(), &opens].concat());
    }
    if let Some(place) = list.decide(&found.path) {
        let mut answer = decided(&name, place);
        if let Some(cache) = list.cache_around(&found.path) {
            answer.extend(b". ");
            answer.extend(cache.as_bytes());
            answer.extend(b" is a cache, and is not searched for the names tenter protects");
        }
        return Ok(answer);
    }
    let reason: &[u8] = if list.has_open_place_below(&found.path) {
        b" is not open: no line opens it, but only something in it"
    } else {
        b" is not in the tent: no line opens it"
    };
    Ok([&name, reason].concat())
}

/// Returns in one line what the place does with the path that is called `name`.
fn decided(name: &[u8], place: &Place) -> Vec<u8> {
    let does: &[u8] = match place.kind {
        Kind::Read => b"open for reading",
        Kind::Write => b"open for writing",
        Kind::ClosedFolder | Kind::ClosedFile => b"closed",
        Kind::Locked => b"open for reading and locked against changes",
        Kind::Link => b"a link",
        Kind::PutIn => b"a file that each tent has a copy of",
        Kind::EmptyFolder => b"an empty folder",
        Kind::Sockets => b"open for reading, and so are its sockets for use",
    };
    let decider = decider_text(place.decider.as_ref());
    [
        name,
        b" is ",
        does,
        b": ",
        &decider,
        b" decides, for ",
        place.path.as_bytes(),
    ]
    .concat()
}
