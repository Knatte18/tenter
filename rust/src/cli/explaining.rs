//! Writes what an agent can read about its tent.

use std::ops::Not;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use crate::door;
use crate::finished::List;

/// The text for every tent. It names where the lines about git and the path of the policy go.
const EXPLANATION: &str = include_str!("explanation.txt");
const GIT_PLACE: &str = "{git}";
const POLICY_PLACE: &str = "{policy}";

/// The words of the policy for the commands that are refused whole over a file that they cannot change.
const CHANGING_FILES: [&str; 10] = [
    "rm",
    "mv",
    "restore",
    "reset",
    "checkout",
    "switch",
    "revert",
    "cherry-pick",
    "clean",
    "merge",
];

/// Returns what the agent in a tent with the finished list can read. `policy` is the full path of the policy.
pub fn explanation(list: &List, policy: &Path) -> Vec<u8> {
    let words: Vec<&[u8]> = list.git_commands.iter().map(|one| one.as_bytes()).collect();
    let about = about_git(&door::in_order(&words), list.holds_git());
    let text = EXPLANATION.replace(GIT_PLACE, &about);
    let (before, after) = text
        .split_once(POLICY_PLACE)
        .expect("the text built into the program has room for the path of the policy");
    [
        before.as_bytes(),
        policy.as_os_str().as_bytes(),
        after.as_bytes(),
    ]
    .concat()
}

/// Returns the lines about git for a tent whose git door takes what the words stand for.
/// `holds_git` says whether the tent has git at all.
fn about_git(words: &[&str], holds_git: bool) -> String {
    let named = |wanted: &[&str]| {
        let names = words.iter().filter(|word| wanted.contains(word));
        let names: Vec<String> = names.map(|word| format!("git {word}")).collect();
        names.is_empty().not().then(|| door::joined(&names, "and"))
    };
    let works = match named(words) {
        Some(works) => format!("but {works} work there"),
        None => "and no git command can change it".to_owned(),
    };
    let mut lines = vec![format!(
        "- A .git that was here at the start is locked, {works}."
    )];
    if words.contains(&"commit") {
        lines.push("  Give the message of a commit with -m.".into());
    }
    if let Some(taking) = named(&["add", "commit"]) {
        lines.push(format!(
            "  A file that {taking} cannot take is left out and named."
        ));
    }
    if let Some(changing) = named(&CHANGING_FILES) {
        lines.push(format!(
            "  {changing} change nothing at all when one of the files is closed or locked, and name it."
        ));
    }
    if words.contains(&"restore") {
        lines.push("  git reset -- <file> and git checkout -- <file> work too.".into());
    }
    let losing = [("reset", "git reset --hard"), ("clean", "git clean -f")];
    let losing = losing.iter().filter(|(word, _)| words.contains(word));
    let losing: Vec<&str> = losing.map(|(_, command)| *command).collect();
    if !losing.is_empty() {
        lines.push(format!(
            "  With {}, work that is in no commit is gone for good.",
            door::joined(&losing, "and")
        ));
    }
    if words.contains(&"merge") {
        lines.push(
            "  git merge takes only --ff-only. Ask for any other merge to be done outside.".into(),
        );
    }
    let mut failing = vec!["switch", "stash", "rebase"];
    failing.retain(|word| !words.contains(word));
    lines.push(format!(
        "  What else changes it fails, such as git {}. Ask for it to be run outside.",
        door::joined(&failing[..2], "and")
    ));
    let ways = door::ways_round(words);
    let ways = ways
        .iter()
        .map(|way| format!(" {}{}.", way[..1].to_uppercase(), &way[1..]));
    lines.push(format!(" {}", ways.collect::<String>()));
    let others = door::words_beside(words);
    if holds_git && !others.is_empty() {
        lines.push(format!(
            "  The policy can let in more. With the pack git, its line git names every command that works, and can also hold\n  {}.",
            door::joined(&others, "and")
        ));
    }
    lines.push("  In a repository you make yourself, all of git works.\n".into());
    lines.join("\n")
}
