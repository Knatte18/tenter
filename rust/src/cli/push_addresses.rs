//! Finds the repositories that an agent can push from, with the address that each sends to.

use std::path::Path;
use std::time::Duration;

use crate::doors::git_door::doorman::judge::find_in;
use crate::doors::git_door::doorman::push_address::read_push_address;
use crate::finished::{List, PushAddress};

/// How long git may take to read the address of one repository.
const LONGEST_READING: Duration = Duration::from_secs(5);

/// Where the repositories of a tent send their branches.
#[derive(Default)]
pub struct Pushes {
    /// One for each repository, which all its worktrees share.
    pub addresses: Vec<PushAddress>,
    /// For each repository with an address that the door does not send to, the words that tell the user so.
    /// They are not safe to print.
    pub refused: Vec<Vec<u8>>,
}

/// Returns where a tent with the list can push. That is nowhere when the policy does not let in a push,
/// or when a doorman of the user's own gets it. `git` is the full path of the real git.
pub fn find_pushes(list: &List, git: &Path) -> Pushes {
    let mut pushes = Pushes::default();
    let mut words = list.git_commands.iter();
    if !list.calls_git_doorman() || !words.any(|word| word.as_bytes() == b"push") {
        return pushes;
    }
    let mut seen = Vec::new();
    for one in &list.repositories {
        let Some(folder) = &one.folder else {
            continue;
        };
        if seen.contains(&&one.common_folder) {
            continue;
        }
        // The doorman refuses a command in any other checkout.
        let Ok(checkout) = find_in(list, folder.as_bytes()) else {
            continue;
        };
        seen.push(&one.common_folder);
        match read_push_address(git, &checkout, LONGEST_READING) {
            Ok(Some(destination)) => pushes.addresses.push(PushAddress {
                repository: one.common_folder.clone(),
                address: destination.address,
            }),
            Ok(None) => {}
            Err(reason) => {
                let start: &[u8] = b"no agent can push from ";
                let words = [start, folder.as_bytes(), b": ", &reason].concat();
                pushes.refused.push(words);
            }
        }
    }
    pushes
}
