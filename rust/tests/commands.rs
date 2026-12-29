//! Tests the one table of the commands of tenter, and the scripts for completion that are made from it.

use std::fs;
use std::path::Path;
use std::process::Command as Process;

use serde_json::{Value, json};

use tenter_tent::cli::commands::{Command, Does, TENTER};

const TENTER_TENT: &str = env!("CARGO_BIN_EXE_tenter-tent");
const COMMANDS: &str = include_str!("../../examples/commands.json");

/// Returns the completion script for the shell.
fn script(shell: &str) -> String {
    let printed = Process::new(TENTER_TENT)
        .args(["command-line", "completion", shell])
        .output()
        .unwrap();
    assert!(printed.status.success(), "{printed:?}");
    String::from_utf8(printed.stdout).unwrap()
}

/// Returns the command and every one below it, each with the names that lead to it.
fn all_below(command: &'static Command, before: &str) -> Vec<(String, &'static Command)> {
    let name = format!("{before}{}", command.name);
    let below = command.below.iter();
    let below = below.flat_map(|one| all_below(one, &format!("{name} ")));
    [(name.clone(), command)].into_iter().chain(below).collect()
}

#[test]
fn every_command_and_option_has_a_line_and_is_in_every_script() {
    let scripts = ["bash", "zsh", "fish"].map(|shell| (shell, script(shell)));
    let is_in = |script: &str, name: &str| {
        let is_sign = |sign: char| !sign.is_ascii_alphanumeric() && sign != '-';
        script
            .split(is_sign)
            .any(|word| word.trim_start_matches('-') == name)
    };
    let all = all_below(&TENTER, "");
    assert!(all.iter().any(|(name, _)| name == "tenter completion fish"));
    for (path, command) in all {
        let is_told = !command.about.is_empty();
        assert_eq!(is_told, command.does != Does::Elsewhere, "{path}");
        // These two say all in one line.
        if is_told && path != "tenter" && path != "tenter help" {
            assert!(command.about.contains('\n'), "{path} has no longer text");
        }
        let options = command.options.iter();
        let options = options.map(|option| (option.name, option.line));
        for (name, line) in [(command.name, command.line)].into_iter().chain(options) {
            let is_one_line = line.starts_with(|first: char| first.is_ascii_lowercase())
                && !line.contains('\n')
                && !line.ends_with('.');
            assert!(is_one_line, "{path}: {name} has the line {line:?}");
            for (shell, script) in &scripts {
                assert!(is_in(script, name), "{path}: {shell} does not name {name}");
            }
        }
    }
}

#[test]
fn the_commands_that_are_done_elsewhere_are_those_of_the_example() {
    let elsewhere = TENTER.below.iter();
    let elsewhere = elsewhere.filter(|command| command.does == Does::Elsewhere);
    let described: Vec<Value> = elsewhere
        .map(|command| {
            let options = command.options.iter().map(|option| {
                json!({"name": option.name, "line": option.line, "takes_folder": option.takes_folder})
            });
            let options: Vec<Value> = options.collect();
            let options = if options.is_empty() {
                Value::Null
            } else {
                options.into()
            };
            json!({"name": command.name, "line": command.line, "options": options})
        })
        .collect();
    let example: Value = serde_json::from_str(COMMANDS).unwrap();
    assert_eq!(Value::from(described), example);
}

#[test]
fn bash_completes_commands_options_folders_and_files() {
    let folder = Path::new(env!("CARGO_TARGET_TMPDIR")).join("completion");
    fs::create_dir_all(folder.join("docs")).unwrap();
    fs::write(folder.join("dog.txt"), "").unwrap();
    let script = script("bash");
    let run = format!(
        "{script}\nCOMP_WORDS=(tenter \"$@\")\nCOMP_CWORD=$#\n_tenter\nprintf '%s\\n' \"${{COMPREPLY[@]}}\""
    );
    let all = "init up run show list camps log down completion help";
    let cases: &[(&[&str], &str)] = &[
        (&[""], all),
        (&["d"], "down"),
        (&["--h"], "--help"),
        (&["up", ""], "docs"),
        (&["up", "--y"], "--yes"),
        (&["up", "docs", "--y"], "--yes"),
        (&["up", "docs", ""], ""),
        (&["show", "do"], "docs dog.txt"),
        (&["run", "--w"], "--write"),
        (&["run", "--write", "do"], "docs"),
        (&["run", "--write", "=", "do"], "docs"),
        (&["run", "--write", "="], "docs"),
        (&["run", "--write", "docs", "do"], "docs dog.txt"),
        (&["run", "--write", "=", "docs", "--w"], "--write"),
        (&["run", "sh", "--w"], ""),
        (&["log", "--r"], "--refused"),
        (&["log", ""], ""),
        (&["completion", ""], "bash zsh fish"),
        (&["help", "l"], "list log"),
        (&["help", "completion", "f"], "fish"),
        (&["help", "up", ""], ""),
    ];
    for (words, want) in cases {
        let completed = Process::new("bash")
            .args(["--norc", "-c", &run, "bash"])
            .args(*words)
            .current_dir(&folder)
            .output()
            .unwrap();
        let said = String::from_utf8_lossy(&completed.stderr);
        assert_eq!(said, "", "{words:?}");
        let printed = String::from_utf8(completed.stdout).unwrap();
        let mut offered: Vec<&str> = printed.split_whitespace().collect();
        let mut want: Vec<&str> = want.split_whitespace().collect();
        offered.sort_unstable();
        want.sort_unstable();
        assert_eq!(offered, want, "{words:?}");
    }
    fs::remove_dir_all(&folder).unwrap();
}
