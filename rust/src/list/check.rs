//! The rules of a list that concern more than one value, all of which can be checked from the list alone.

use std::collections::HashSet;

use super::{CERTIFICATES_FILE, FullPath, List, Place, Relay, Variable};
use crate::escape;
use crate::filter::Made;
use crate::refusal::Refusal;

/// What each tent has of its own, whatever the list says.
const OWN_PLACES: [&str; 9] = [
    "/proc",
    "/dev",
    "/etc/tenter",
    "/run/tenter/tenter",
    "/run/tenter/bin",
    "/run/tenter/git",
    "/run/tenter/outside",
    "/run/tenter/sockets",
    CERTIFICATES_FILE,
];

/// Refuses a list that breaks a rule.
pub fn check(list: &List) -> Result<(), Refusal> {
    check_no_place_twice(&list.finished.places)?;
    check_own_places(list)?;
    check_variables(&list.finished.environment)?;
    if !list.user.home.as_bytes().starts_with(b"/") {
        return Err(Refusal::new("the path of the home folder is not full"));
    }
    check_relays(&list.relays, list.socket_folder.is_some())?;
    if list.finished.memory.is_some() != list.systemd_run.is_some() {
        return Err(Refusal::new(
            "a list has a limit on memory and the program that sets it, or neither",
        ));
    }
    check_what_runs(list)
}

/// Refuses places that come twice. They must be sorted.
fn check_no_place_twice(places: &[Place]) -> Result<(), Refusal> {
    for pair in places.windows(2) {
        let path = pair[0].path.as_bytes();
        if path == pair[1].path.as_bytes() {
            let path = escape::text(path);
            return Err(Refusal::new(format!("the place {path} comes twice")));
        }
    }
    Ok(())
}

/// Reports whether a readable place at the path would hide what each tent has of its own beside its small files,
/// or open something in `/proc`.
pub fn hides_own_place(path: &FullPath) -> bool {
    OWN_PLACES.iter().any(|own| path.covers(own.as_bytes())) || path.lies_in(b"/proc")
}

/// Refuses a readable place that would hide what each tent has of its own, or that opens something in `/proc`.
fn check_own_places(list: &List) -> Result<(), Refusal> {
    let files = list.files();
    for Place { path, kind, .. } in &list.finished.places {
        let hides_file = files.iter().any(|file| path.covers(file.path.as_bytes()));
        if kind.is_readable() && (hides_file || hides_own_place(path)) {
            let path = escape::text(path.as_bytes());
            return Err(Refusal::new(format!(
                "the place {path} opens what each tent has of its own"
            )));
        }
    }
    Ok(())
}

/// Refuses a variable whose name is empty, holds the sign that ends a name, or is `PATH`.
fn check_variables(variables: &[Variable]) -> Result<(), Refusal> {
    for Variable { name, .. } in variables {
        let name = name.as_bytes();
        if name.is_empty() || name.contains(&b'=') || name == b"PATH" {
            let name = escape::text(name);
            return Err(Refusal::new(format!(
                "a variable has the wrong name \"{name}\""
            )));
        }
    }
    Ok(())
}

/// Refuses relays that lead nowhere, that lead out of the socket folder, or that share a port.
fn check_relays(relays: &[Relay], has_socket_folder: bool) -> Result<(), Refusal> {
    if !relays.is_empty() && !has_socket_folder {
        return Err(Refusal::new("the list has relays and no socket folder"));
    }
    let mut ports = HashSet::new();
    for Relay { port, socket } in relays {
        let socket = socket.as_bytes();
        if matches!(socket, b"" | b"." | b"..") || socket.contains(&b'/') {
            return Err(Refusal::new(format!(
                "the socket of port {port} is not a name in the socket folder"
            )));
        }
        if !ports.insert(port) {
            return Err(Refusal::new(format!("two relays have the port {port}")));
        }
    }
    Ok(())
}

/// Refuses a list whose program has an empty path, or that has a program, orders or a moved place
/// which its kind does not have.
fn check_what_runs(list: &List) -> Result<(), Refusal> {
    let mut places = list.finished.places.iter();
    if list.kind != Made::RoomForTheCommand && places.any(|place| place.source.is_some()) {
        return Err(Refusal::new(
            "only a room for the command has something at another path than its own",
        ));
    }
    let path = list
        .program
        .as_ref()
        .and_then(|program| program.path.as_ref());
    if path.is_some_and(|path| path.as_bytes().is_empty()) {
        return Err(Refusal::new("the program has an empty path"));
    }
    let has_full_path = path.is_some_and(|path| path.as_bytes().starts_with(b"/"));
    let reason = match (list.kind, &list.program, list.orders) {
        (Made::Tent | Made::RoomForTheCommand, _, Some(_)) => {
            "only a room for questions takes orders"
        }
        (Made::RoomForTheCommand, _, None) if !has_full_path => {
            "a room for the command has a program with a full path"
        }
        (Made::RoomForQuestions, Some(_), _) => "a room for questions has no program",
        (Made::RoomForQuestions, None, None) => "a room for questions has a socket for orders",
        _ => return Ok(()),
    };
    Err(Refusal::new(reason))
}
