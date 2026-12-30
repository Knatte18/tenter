//! Tells what keeps a command from replacing or removing a file or folder of the project:
//! the list of the asking tent, and what the other running tents of the camp have closed or locked.

use std::collections::{BTreeMap, BTreeSet};
use std::ops::Bound;
use std::sync::Arc;

use super::changes::stays;
use super::judge::decider_text;
use crate::finished::{Kind, Place};
use crate::look_up::parent;

/// The places of the finished list of one running tent.
pub type TentPlaces = Arc<Vec<Place>>;

/// The places of one tent by their paths, but for the links.
struct ByPath<'a>(BTreeMap<&'a [u8], &'a Place>);

impl<'a> ByPath<'a> {
    fn of(places: &'a [Place]) -> Self {
        let places = places.iter().filter(|place| place.kind != Kind::Link);
        Self(places.map(|place| (place.path.as_bytes(), place)).collect())
    }

    /// Returns the place that decides for what lies right above the full path.
    fn around(&self, path: &[u8]) -> Option<&'a Place> {
        let mut folder = path;
        while folder != b"/" {
            folder = parent(folder);
            if let Some(place) = self.0.get(folder) {
                return Some(place);
            }
        }
        None
    }

    /// Returns the places at the full path and below it.
    fn at_and_below(&self, path: &[u8]) -> impl Iterator<Item = &'a Place> {
        let below = [path, b"/"].concat();
        let from: (Bound<&[u8]>, Bound<&[u8]>) = (Bound::Included(&below), Bound::Unbounded);
        let inside: Vec<&Place> = self
            .0
            .range::<[u8], _>(from)
            .take_while(|(path, _)| path.starts_with(&below))
            .map(|(_, place)| *place)
            .collect();
        self.0.get(path).copied().into_iter().chain(inside)
    }
}

/// What the asking tent and the others hold in place.
pub(super) struct Reach<'a> {
    own: ByPath<'a>,
    others: Vec<ByPath<'a>>,
}

impl<'a> Reach<'a> {
    /// Returns the reach of the tent with the places `own`, beside the other running tents of its camp.
    pub fn new(own: &'a [Place], others: &'a [TentPlaces]) -> Self {
        Self {
            own: ByPath::of(own),
            others: others.iter().map(|one| ByPath::of(one)).collect(),
        }
    }

    /// Returns the path that is held in place, and why, when the file or folder at the full path
    /// cannot be replaced or removed with all that lies in it, but for the full paths in `kept`, which stay.
    /// The words are not safe to print.
    pub fn held_by(&self, path: &[u8], kept: &BTreeSet<Vec<u8>>) -> Option<(Vec<u8>, Vec<u8>)> {
        // A place is a mount of its own, and nothing can take its name away.
        let mut own = self.own.at_and_below(path);
        if let Some(place) = own.find(|place| !stays(kept, place.path.as_bytes())) {
            return Some((place.path.as_bytes().to_vec(), own_reason(place)));
        }
        match self.own.around(path) {
            Some(place) if place.kind == Kind::Write => {}
            Some(place) => return Some((path.to_vec(), own_reason(place))),
            None => return Some((path.to_vec(), b"not open in this tent".to_vec())),
        }
        self.others.iter().find_map(|other| {
            let below = other.at_and_below(path);
            // What lies there can be written over in both tents, but the mount would go with the file.
            let inside = below
                .into_iter()
                .find(|place| place.kind != Kind::Write && !stays(kept, place.path.as_bytes()));
            let around = other.around(path).filter(|place| is_lock(other, place));
            let place = inside.or(around)?;
            let held = if inside.is_some() {
                place.path.as_bytes()
            } else {
                path
            };
            let start = format!("{} in another running tent by ", state_of(place.kind));
            Some((
                held.to_vec(),
                [start.as_bytes(), &decider_text(place)].concat(),
            ))
        })
    }
}

/// Reports whether a file in the place counts as closed or locked in its tent, and not only as closed to writing
/// with all that lies around it.
fn is_lock(tent: &ByPath, place: &Place) -> bool {
    match place.kind {
        Kind::Write | Kind::Link => false,
        Kind::Read | Kind::Sockets | Kind::EmptyFolder => tent
            .around(place.path.as_bytes())
            .is_some_and(|around| around.kind == Kind::Write),
        Kind::ClosedFolder | Kind::ClosedFile | Kind::Locked | Kind::PutIn => true,
    }
}

/// Returns why the asking tent cannot replace what lies in the place.
fn own_reason(place: &Place) -> Vec<u8> {
    let start = format!("{} in this tent by ", state_of(place.kind));
    [start.as_bytes(), &decider_text(place)].concat()
}

/// Returns the word for what a tent does with a place of the kind.
fn state_of(kind: Kind) -> &'static str {
    match kind {
        Kind::ClosedFolder | Kind::ClosedFile => "closed",
        Kind::Locked => "locked",
        Kind::PutIn => "put in as a copy",
        Kind::Read | Kind::Sockets | Kind::EmptyFolder => "open only for reading",
        Kind::Write => "opened by a path of its own",
        Kind::Link => unreachable!("the links are left out"),
    }
}
