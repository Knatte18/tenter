//! The git door: the table of the commands that it takes, the shim that stands where `git` is in a tent,
//! and the doorman outside, which judges a command and carries it out.

pub mod doorman;
pub(crate) mod shim;
pub(crate) mod table;
