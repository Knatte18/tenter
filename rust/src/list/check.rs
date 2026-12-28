//! The rules of a list that concern more than one value, all of which can be checked from the list alone.

use std::cmp::Ordering;
use std::collections::HashSet;

use super::{List, Place, Relay, Variable};
use crate::escape;
use crate::refusal::Refusal;

/// What each tent has of its own, whatever the list says.
const OWN_PLACES: [&str; 7] = [
    "/proc",
    "/dev",
    "/etc/tenter",
    "/run/tenter/tenter",
    "/run/tenter/git",
    "/run/tenter/sockets",
    "/run/tenter/certificates.pem",
];

/// Refuses a list that breaks a rule.
pub fn check(list: &List) -> Result<(), Refusal> {
    if list.filter.is_empty() {
        return Err(Refusal::new("the list has an empty system call filter"));
    }
    check_order(&list.places)?;
    check_own_places(list)?;
    check_variables(&list.environment)?;
    check_relays(&list.relays, list.socket_folder.is_some())?;
    check_what_runs(list)
}

/// Refuses places that are not sorted part by part between the slashes, or that come twice.
fn check_order(places: &[Place]) -> Result<(), Refusal> {
    for pair in places.windows(2) {
        let (before, after) = (&pair[0].path, &pair[1].path);
        let fault = match before.parts().cmp(after.parts()) {
            Ordering::Less => continue,
            Ordering::Equal => "comes twice",
            Ordering::Greater => "comes too late",
        };
        let path = escape::text(before.as_bytes());
        return Err(Refusal::new(format!("the place {path} {fault}")));
    }
    Ok(())
}

/// Refuses a readable place that would hide what each tent has of its own, or that opens something in `/proc`.
fn check_own_places(list: &List) -> Result<(), Refusal> {
    let written = list.files.iter().map(|file| file.path.as_bytes());
    let own: Vec<&[u8]> = OWN_PLACES
        .iter()
        .map(|path| path.as_bytes())
        .chain(written)
        .collect();
    for Place { path, kind } in &list.places {
        let hides_own = own.iter().any(|own| path.covers(own));
        if kind.is_readable() && (hides_own || path.lies_in(b"/proc")) {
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

/// Refuses a list whose program has an empty path, or whose program, orders and filter for orders do not fit together.
fn check_what_runs(list: &List) -> Result<(), Refusal> {
    let path = list
        .program
        .as_ref()
        .and_then(|program| program.path.as_ref());
    if path.is_some_and(|path| path.as_bytes().is_empty()) {
        return Err(Refusal::new("the program has an empty path"));
    }
    let reason = match (&list.program, list.orders, &list.order_filter) {
        (Some(_), Some(_), _) => "the list has both a program and orders",
        (_, Some(_), None) => "the list has orders and no filter for them",
        (_, None, Some(_)) => "the list has a filter for orders and no orders",
        (_, _, Some(filter)) if filter.is_empty() => "the list has an empty filter for orders",
        _ => {
            if !list.replaces_first || path.is_some_and(|path| path.as_bytes().starts_with(b"/")) {
                return Ok(());
            }
            "only a program with a full path can replace the first one"
        }
    };
    Err(Refusal::new(reason))
}
