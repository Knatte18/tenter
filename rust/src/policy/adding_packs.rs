//! Puts packs in a policy, and beside the pack for git the line that lists its commands.
//! It takes nothing away from what the policy says already.

use super::adding::{add_value, line_of, line_with, lists_value};
use super::{GIT_PACK, Policy, Reader};
use crate::doors::git_door::table::FIRST_WORDS;

/// The key that lists the packs.
const PACKS_KEY: &str = "packs";

/// The key that lists the commands of git.
const GIT_KEY: &str = "git";

/// A policy with packs put in it.
#[derive(Debug, PartialEq, Eq)]
pub struct AddedPacks {
    /// The whole policy, which is the one from before when `lines` is empty.
    pub content: Vec<u8>,
    /// Each line that came, with nothing in it that was there before, as in `packs: [go]`.
    pub lines: Vec<String>,
    /// The packs asked for that were listed already.
    pub listed: Vec<String>,
    /// Whether the pack for git was asked for and the line with its commands was there already.
    pub had_git_line: bool,
}

/// Returns the policy with the packs in it, and with the first commands of git when the pack for git is among them
/// and no line lists any. There is nothing when the policy cannot be changed with all the rest known to stay the same.
/// The pack for git goes in before the others, which keep their order. No pack may be named twice.
pub fn add_packs(content: &[u8], packs: &[&str]) -> Option<AddedPacks> {
    let mut added = AddedPacks {
        content: content.to_vec(),
        lines: Vec::new(),
        listed: Vec::new(),
        had_git_line: false,
    };
    let mut ordered = packs.to_vec();
    // A policy with a line git is refused until it lists the pack for git.
    ordered.sort_by_key(|pack| *pack != GIT_PACK);
    for pack in &ordered {
        if lists_value(&added.content, PACKS_KEY, pack) {
            added.listed.push((*pack).to_owned());
        } else {
            added.content = add_value(&added.content, PACKS_KEY, pack)?;
            added.lines.push(line_with(PACKS_KEY, pack));
        }
    }
    if packs.contains(&GIT_PACK) {
        added.had_git_line = has_key(&added.content, GIT_KEY);
        if !added.had_git_line {
            for word in FIRST_WORDS {
                added.content = add_value(&added.content, GIT_KEY, word)?;
            }
            added.lines.push(line_of(GIT_KEY, &FIRST_WORDS));
        }
    }
    Some(added)
}

/// Returns the lines that the policy must have in place of its own to hold the packs too.
pub fn lines_with_packs(policy: &Policy, packs: &[&str]) -> Vec<String> {
    let mut names: Vec<&str> = policy.packs.iter().map(|name| name.text.as_str()).collect();
    for pack in packs {
        if !names.contains(pack) {
            names.push(pack);
        }
    }
    let mut lines = vec![line_of(PACKS_KEY, &names)];
    if packs.contains(&GIT_PACK) && policy.git.is_none() {
        lines.push(line_of(GIT_KEY, &FIRST_WORDS));
    }
    lines
}

/// Reports whether the policy has the key, whatever stands under it. Content that cannot be read has none.
fn has_key(content: &[u8], key: &str) -> bool {
    let pairs = Reader::new(b"", false).pairs(content);
    pairs.is_ok_and(|pairs| pairs.iter().any(|(word, _)| word.text() == key))
}
