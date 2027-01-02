//! Writes what an agent can read about its tent.

use std::ops::Not;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use super::output::readable;
use crate::doors::git_door::table;
use crate::finished::{List, OutsideCommand, size_text};

/// The text for every tent. It names where the lines about git, those about commands outside,
/// those about memory and the path of the policy go.
const EXPLANATION: &str = include_str!("explanation.txt");
const MEMORY_PLACE: &str = "{memory}";
const GIT_PLACE: &str = "{git}";
const OUTSIDE_PLACE: &str = "{outside}";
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
    let words = table::in_order(&words);
    let has_commands = !table::commands_among(&words).is_empty();
    let about = if list.holds_git() && list.has_own_git_doorman() && has_commands {
        about_own_doorman(&words)
    } else {
        about_git(&words, list.holds_git())
    };
    let (before, after) = EXPLANATION
        .split_once(POLICY_PLACE)
        .expect("the text built into the program has room for the path of the policy");
    let before = before
        .replace(GIT_PLACE, &about)
        .replace(OUTSIDE_PLACE, &about_outside(list))
        .replace(MEMORY_PLACE, &about_memory(list));
    [
        before.as_bytes(),
        policy.as_os_str().as_bytes(),
        after.as_bytes(),
    ]
    .concat()
}

/// Returns the lines about the limit on the memory of the tent, which are none when there is no limit.
fn about_memory(list: &List) -> String {
    let Some(limit) = &list.memory else {
        return String::new();
    };
    format!(
        "- All programs here share {} of memory at most, and what is written in /tmp and the home folder counts.\n\
         \x20 At the limit a program is killed, with exit code 137 in a shell.\n\
         \x20 Use less, such as fewer jobs at once, and remove large files there.\n",
        size_text(limit.bytes())
    )
}

/// Returns the lines about the commands of the list that run outside, which are none when there are no such commands.
fn about_outside(list: &List) -> String {
    let commands = &list.outside;
    if commands.is_empty() {
        return String::new();
    }
    let names = commands.iter().map(|command| {
        let name = String::from_utf8_lossy(command.name.as_bytes());
        let takes = if command.takes_arguments {
            " [argument]..."
        } else {
            ""
        };
        // The name git alone starts git.
        let before = if command.is_git_doorman() {
            "tenter outside "
        } else {
            ""
        };
        let hides = list
            .program_hidden_by(command)
            .map_or_else(String::new, |hidden| {
                let hidden = readable(hidden.as_os_str().as_bytes());
                format!("  (hides {hidden}, which its full path still starts)")
            });
        format!("  {before}{name}{takes}{hides}\n")
    });
    let names: String = names.collect();
    let by_name = commands.iter().find(|command| !command.is_git_doorman());
    let same = by_name.map_or_else(String::new, |command| {
        let name = String::from_utf8_lossy(command.name.as_bytes());
        let but_git = if commands.iter().any(OutsideCommand::is_git_doorman) {
            " but git"
        } else {
            ""
        };
        format!(
            "  tenter outside {name} does the same as {name}, and so for each name{but_git}.\n\
             \x20 In a shell, a name listed here that the shell has itself, as test would be, needs tenter outside.\n"
        )
    });
    format!(
        "- These commands run outside the tent, and start in the folder you stand in:\n{names}{same}\
         \x20 Exit code 125 and \"tenter: error:\" mean that tenter refused or stopped it, and why.\n\
         \x20 /tmp there is not /tmp here: send contents on standard input.\n\
         \x20 A call takes all your input, also when the command reads none:\n\
         \x20 in a loop that reads a list, end it with < /dev/null.\n"
    )
}

/// Returns the lines about git for a tent where a program of the user's own takes what the words stand for.
/// There is at least one word.
fn about_own_doorman(words: &[&str]) -> String {
    let names: Vec<String> = table::commands_among(words)
        .iter()
        .map(|word| format!("git {word}"))
        .collect();
    format!(
        "- A .git that was here at the start is locked. A program of the user's outside the tent gets {},\n\
         \x20 and does it or says why not. A command that goes to it reads your input:\n\
         \x20 in a loop that reads a list, end it with < /dev/null.\n\
         \x20 A git command that does not go to it cannot change that .git in the tent.\n\
         \x20 In a repository you make yourself, all of git works.\n",
        table::joined(&names, "and")
    )
}

/// Returns the lines about git for a tent whose git door takes what the words stand for.
/// `holds_git` says whether the tent has git at all.
fn about_git(words: &[&str], holds_git: bool) -> String {
    let named = |wanted: &[&str]| {
        let names = words.iter().filter(|word| wanted.contains(word));
        let names: Vec<String> = names.map(|word| format!("git {word}")).collect();
        names.is_empty().not().then(|| table::joined(&names, "and"))
    };
    let works = match named(&table::commands_among(words)) {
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
            "  {changing} change nothing at all when one of the files is closed or locked, \
             or when a link that they would make leads out of what the tent opens, and name it."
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
            table::joined(&losing, "and")
        ));
    }
    if words.contains(&"merge") {
        lines.push(
            "  git merge takes only --ff-only. Ask for any other merge to be done outside.".into(),
        );
    }
    if words.contains(&"push") {
        lines.push(
            "  git push, git push origin <branch> and git push -u origin <branch> send the branch that is checked out, \
             and nothing else. It is out of the machine at once.\n\
             \x20 The name origin/<branch> here moves only when someone fetches outside."
                .into(),
        );
        if !words.contains(&table::PUSH_MAIN) {
            lines.push("  A main branch, such as main, cannot be pushed to.".into());
        }
    }
    let mut failing = vec!["switch", "stash", "rebase"];
    failing.retain(|word| !words.contains(word));
    lines.push(format!(
        "  What else changes it fails, such as git {}. Ask for it to be run outside.",
        table::joined(&failing[..2], "and")
    ));
    let ways = table::ways_round(words);
    let ways = ways
        .iter()
        .map(|way| format!(" {}{}.", way[..1].to_uppercase(), &way[1..]));
    lines.push(format!(" {}", ways.collect::<String>()));
    let others = table::words_beside(words);
    if holds_git && !others.is_empty() {
        lines.push(format!(
            "  The policy can let in more. With the pack git, its line git names every command that works, and can also hold\n  {}.",
            table::joined(&others, "and")
        ));
    }
    lines.push("  In a repository you make yourself, all of git works.\n".into());
    lines.join("\n")
}
