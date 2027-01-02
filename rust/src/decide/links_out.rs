//! Finds the links that lead out of what a tent opens, in the folders that it can write in, and names them.

use std::collections::HashSet;

use super::levels::full_path;
use super::lines::GIT_NAME;
use super::look_up::{join, names, read_target};
use crate::finished::{Kind, LinkOut, List, PassedFolders};

/// The most links that are named at once.
const MOST_NAMED: usize = 10;

/// The names of the links that lie directly in a folder.
pub struct LinksIn {
    /// The looked-up path of the folder.
    pub folder: Vec<u8>,
    pub names: Vec<Vec<u8>>,
}

/// Returns those of the links that lead out of what the list opens, each once and sorted by path.
/// It passes over a link that no program in the tent can change, one in a cache that is not searched,
/// and one in a git folder.
pub fn links_out(list: &List, found: &[LinksIn]) -> Vec<LinkOut> {
    let places = list.places.iter().map(|place| place.path.as_bytes());
    let places: HashSet<&[u8]> = places.collect();
    let passed = PassedFolders::default();
    let mut links = Vec::new();
    for LinksIn { folder, names } in found {
        if !is_searched(list, folder) {
            continue;
        }
        for name in names {
            let path = join(folder, name);
            if places.contains(path.as_slice()) {
                continue;
            }
            // A link that is gone leads nowhere.
            let Some(target) = read_target(&path) else {
                continue;
            };
            if let Some(leads_to) = list.way_out_on_disk(folder, &target, &passed) {
                let path = full_path(&path);
                links.push(LinkOut { path, leads_to });
            }
        }
    }
    links.sort();
    links.dedup();
    links
}

/// Reports whether a program in the tent can make links in the folder, and those there are to be named.
fn is_searched(list: &List, folder: &[u8]) -> bool {
    let around = list.decide(folder);
    around.is_some_and(|place| place.kind == Kind::Write)
        && list.cache_around(folder).is_none()
        && !names(folder).any(|name| name == GIT_NAME)
}

/// Returns what the user must know about the links that led out when the list was made, when there are any.
/// The text can hold any bytes.
pub fn describe_links_out(list: &List) -> Option<Vec<u8>> {
    describe(b"links lead out of what the tent opens", &list.links_out)
}

/// Returns a text that begins with the words, names the links with where each leads, and says what they can do.
/// There is none without a link.
pub fn describe(words: &[u8], links: &[LinkOut]) -> Option<Vec<u8>> {
    if links.is_empty() {
        return None;
    }
    let named = links.iter().take(MOST_NAMED);
    let named: Vec<Vec<u8>> = named
        .map(|link| [link.path.as_bytes(), b" -> ", link.leads_to.as_bytes()].concat())
        .collect();
    let more = match links.len().saturating_sub(MOST_NAMED) {
        0 => String::new(),
        more => format!(" and {more} more"),
    };
    let parts: [&[u8]; 4] = [
        words,
        b", and a program outside that writes to such a name changes what it leads to: ",
        &named.join(b", ".as_slice()),
        more.as_bytes(),
    ];
    Some(parts.concat())
}
