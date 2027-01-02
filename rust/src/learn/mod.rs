//! Works out which pack a program needs, from what it was seen to use in a looser tent.
//!
//! It reads what `strace` writes about the calls of the program, and trusts none of it:
//! the program chooses every name there, so a proposal is for a user to read and judge.
//! It starts nothing and changes nothing on the disk.

mod gathering;
mod login_places;
mod proposal;
mod trace;
mod uses;

pub use proposal::{Ground, Proposal};
pub use uses::{Uses, read_uses};
