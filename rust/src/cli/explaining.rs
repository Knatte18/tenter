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

/// Returns what the agent in a tent with the finished list can read. `policy` is the full path of the policy.
pub fn explanation(list: &List, policy: &Path) -> Vec<u8> {
    let words: Vec<&[u8]> = list.git_commands.iter().map(|one| one.as_bytes()).collect();
    let text = EXPLANATION.replace(GIT_PLACE, &about_git(&door::in_order(&words)));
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
fn about_git(words: &[&str]) -> String {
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
    if let Some(changing) = named(&["rm", "mv", "restore"]) {
        lines.push(format!(
            "  {changing} change nothing at all when one of the files is closed or locked, and name it."
        ));
    }
    if words.contains(&"restore") {
        lines.push("  git reset -- <file> and git checkout -- <file> work too.".into());
    }
    lines.push(
        "  What else changes it fails, such as git switch and stash. Ask for it to be run outside."
            .into(),
    );
    let ways = door::ways_round(words);
    let ways = ways
        .iter()
        .map(|way| format!(" {}{}.", way[..1].to_uppercase(), &way[1..]));
    lines.push(format!(" {}", ways.collect::<String>()));
    lines.push("  In a repository you make yourself, all of git works.\n".into());
    lines.join("\n")
}
