//! The side of a door that lies outside the tents: someone in a tent has a program run there, or code of this one.
//!
//! The one who asks sends a call through a socket of the tent, and gets three pipes for it.
//! What answers the call, the doorman, sees the words of the call, and does the work or refuses it.
//! The door does the rest: the streams, the exit code, the most calls at once, and the end of the work
//! when the one who asked is gone.
//! It hands the outside no open file of the tent, and it does not know what the words of a call mean.

mod group;
pub mod serve;

pub use group::stop_left;
pub(crate) use group::{Group, NotStarted};

/// Environment variables, such as those that a camp was started with, each with its name and value.
pub type Variables = Vec<(Vec<u8>, Vec<u8>)>;
