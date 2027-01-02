//! Lists the keys that a policy and a pack can hold, and words the refusal of any other.

use super::misspaced::colon_reason;
use super::yaml::Node;
use super::{LineError, Reader};
use crate::doors::git_door::table::joined;
use crate::misspelling::is_near;

/// The keys of a policy.
pub(super) const POLICY_KEYS: [&str; 14] = [
    "path", "packs", "git", "memory", "write", "read", "exclude", "sockets", "outside", "commands",
    "scripts", "network", "env", "files",
];

/// The keys of a pack.
pub(super) const PACK_KEYS: [&str; 12] = [
    "write",
    "read",
    "exclude",
    "cache",
    "lock-files",
    "sockets",
    "outside",
    "commands",
    "scripts",
    "network",
    "env",
    "files",
];

/// The keys of an address with rules.
pub(super) const ENTRY_KEYS: [&str; 5] = ["address", "via", "trust", "allow", "login"];

/// The keys of a login.
pub(super) const LOGIN_KEYS: [&str; 6] = ["file", "key", "header", "adds", "expires", "renew"];

impl Reader {
    /// Returns the refusal of a key that is none of the known ones, which are those that can stand where it does.
    /// `place` says where that is, as in ` under login`, and is empty for the file itself.
    pub(super) fn unknown_key(&self, key: &Node, place: &str, known: &[&str]) -> LineError {
        let word = key.text();
        // A known key, a colon and its value are one word when no space follows the colon.
        if let Some((before, _)) = word.split_once(':')
            && known.contains(&before)
        {
            return self.refuse(key, colon_reason(before));
        }
        let in_small_letters = word.to_lowercase();
        let near: Vec<&str> = known
            .iter()
            .copied()
            .filter(|name| is_near(&in_small_letters, name))
            .collect();
        let suggestion = if near.is_empty() {
            String::new()
        } else {
            format!("did you mean {}? ", joined(&near, "or"))
        };
        let all = joined(known, "and");
        let reason = format!("unknown key {word}{place}: {suggestion}tenter knows {all}");
        self.refuse(key, reason)
    }
}

/// Reports whether the word is a key that can stand somewhere in a policy or a pack.
pub(super) fn is_key(word: &str) -> bool {
    [&POLICY_KEYS[..], &PACK_KEYS, &ENTRY_KEYS, &LOGIN_KEYS]
        .iter()
        .any(|keys| keys.contains(&word))
}
