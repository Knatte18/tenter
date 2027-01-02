//! The first program that stays beside the tent's program: it runs the relays to the sockets that lead out,
//! passes signals on, and tells when the program stops, goes on and ends.

mod beside;
mod carry;
mod relay;
mod score;
mod signals;
mod stop;

pub use beside::run;
pub use score::OwnScore;
pub use signals::Signals;

use crate::list::{FullPath, Kind, List};
use crate::refusal::Refusal;
use crate::tent::Plan;

/// Where the sockets that lead out of the tent lie in it.
const SOCKET_FOLDER: &str = "/run/tenter/sockets";

/// Adds the mount of the folder with the sockets that lead out, when the list has one.
pub fn add_mounts(list: &List, plan: &mut Plan) -> Result<(), Refusal> {
    match &list.socket_folder {
        Some(folder) => plan.mount_to_read(folder, SOCKET_FOLDER.as_bytes()),
        None => Ok(()),
    }
}

/// Returns the folders in the tent whose sockets from outside its programs can use.
pub fn socket_folders(list: &List) -> Vec<FullPath> {
    let own = list.socket_folder.iter();
    let own = own.map(|_| FullPath::known(SOCKET_FOLDER));
    let places = list.finished.places.iter();
    let opened = places.filter(|place| matches!(place.kind, Kind::Sockets));
    own.chain(opened.map(|place| place.path.clone())).collect()
}
