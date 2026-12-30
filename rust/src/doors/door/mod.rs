//! The general parts of a door: the call that a tent makes, the side outside that takes it,
//! the wait for a program and its pipes, the queue for what must not run at once,
//! and the running of a program beside the one that stands in its place.
//! It knows neither the policy nor the finished list.

pub(crate) mod beside;
pub mod calling;
pub mod doorway;
pub(crate) mod turns;
pub mod waiting;
