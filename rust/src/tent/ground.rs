//! What a tent has as the machine is now, whatever its list opens: a home folder, and the links that lead to it
//! and to the folders of the system.

use std::fmt::Display;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::OsStringExt;

use crate::escape;
use crate::list::{List, SYSTEM_LINKS};
use crate::look_up::{Link, as_path, is_folder, look_up};
use crate::places;
use crate::refusal::Refusal;

/// The home folder of a tent, and its links beside those that are places of its list.
pub struct Ground {
    /// The looked-up path of the home folder, which is an empty folder in memory in the tent.
    pub home: Vec<u8>,
    /// None lies in or at a place of the list, and no two have the same path.
    pub links: Vec<Link>,
}

impl Ground {
    /// Returns the ground of the list's tent, with the links as they are outside now.
    /// The path of the home folder must lead to a folder or to nothing outside.
    pub fn of(list: &List) -> Result<Self, Refusal> {
        let written = list.user.home.as_bytes();
        let unusable = |reason: &dyn Display| {
            let shown = escape::text(written);
            Refusal::because(&format!("the home folder {shown} cannot be used"), reason)
        };
        let home = look_up(as_path(written)).map_err(|error| unusable(&error))?;
        if home.exists && !is_folder(&home.path) {
            return Err(unusable(&"HOME must lead to a folder or to nothing"));
        }
        let of_the_system = system_links()?;
        let mut links: Vec<Link> = Vec::new();
        for link in home.links.into_iter().chain(of_the_system) {
            let is_added = links.iter().any(|one| one.path == link.path);
            if !is_added && places::decide(list, &link.path).is_none() {
                links.push(link);
            }
        }
        Ok(Self {
            home: home.path,
            links,
        })
    }
}

/// Returns those of the system's links that are links on this machine.
fn system_links() -> Result<Vec<Link>, Refusal> {
    let mut links = Vec::new();
    for path in SYSTEM_LINKS {
        match fs::read_link(as_path(path)) {
            Ok(target) => links.push(Link {
                path: path.to_vec(),
                target: target.into_os_string().into_vec(),
            }),
            // The second is what the kernel says of anything but a link.
            Err(error) if matches!(error.kind(), ErrorKind::NotFound | ErrorKind::InvalidInput) => {
            }
            Err(error) => {
                let shown = escape::text(path);
                let what = format!("the link {shown} of the system cannot be read");
                return Err(Refusal::because(&what, error));
            }
        }
    }
    Ok(links)
}
