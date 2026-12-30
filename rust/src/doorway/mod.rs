//! A door out of a tent: someone in the tent has a program run outside it, or code of this one.
//!
//! The one who asks sends a call through a socket of the tent, and gets three pipes for it.
//! What answers the call, the filter, sees the words of the call, and does the work or refuses it.
//! The door does the rest: the streams, the exit code, the most calls at once, and the end of the work
//! when the one who asked is gone.
//! It hands the outside no open file of the tent, and it does not know what the words of a call mean.

pub mod call;
mod group;
mod pass;
pub mod serve;

pub use group::stop_left;
