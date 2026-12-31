//! Tests the one table of the commands of tenter, the scripts for completion that are made from it,
//! and the version that a build of tenter gets.

use std::env;
use std::ffi::OsStr;
use std::fs;
use std::path::Path;
use std::process::Command as Process;

use tenter::cli::commands::{Command, TENTER};

/// Returns the completion script for the shell.
fn script(shell: &str) -> String {
    let printed = Process::new(env!("CARGO_BIN_EXE_tenter"))
        .args(["completion", shell])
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
        // These two say all in one line.
        if path != "tenter" && path != "tenter help" {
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
fn bash_completes_commands_options_folders_and_files() {
    let folder = Path::new(env!("CARGO_TARGET_TMPDIR")).join("completion");
    fs::create_dir_all(folder.join("docs")).unwrap();
    fs::write(folder.join("dog.txt"), "").unwrap();
    let script = script("bash");
    let run = format!(
        "{script}\nCOMP_WORDS=(tenter \"$@\")\nCOMP_CWORD=$#\n_tenter\nprintf '%s\\n' \"${{COMPREPLY[@]}}\""
    );
    let all = "init up run show list camps log ask outside approve down completion help";
    let cases: &[(&[&str], &str)] = &[
        (&[""], all),
        (&["d"], "down"),
        (&["--h"], "--help"),
        (&["--v"], "--version"),
        (&["up", ""], "docs"),
        (&["up", "--y"], "--yes"),
        (&["up", "docs", "--y"], "--yes"),
        (&["up", "docs", ""], ""),
        (&["show", "do"], "docs dog.txt"),
        (&["show", "--without", "do"], ""),
        (&["run", "--w"], "--write --without"),
        (&["run", "--write", "do"], "docs"),
        (&["run", "--write", "=", "do"], "docs"),
        (&["run", "--write", "="], "docs"),
        (&["run", "--write", "docs", "do"], "docs dog.txt"),
        (&["run", "--write", "=", "docs", "--wr"], "--write"),
        (&["run", "--without", "=", "do"], ""),
        (&["run", "--without", "go", "do"], "docs dog.txt"),
        (&["run", "sh", "--w"], ""),
        (&["run", "--label", "do"], ""),
        (&["outside", "do"], ""),
        (&["outside", "queue", "do"], "docs dog.txt"),
        (&["outside", "queue", "--h"], ""),
        (&["log", "--r"], "--refused"),
        (&["log", ""], ""),
        (&["ask", ""], "network commands read write"),
        (&["ask", "read", ""], ""),
        (&["approve", ""], ""),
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

/// Runs the program to its end, which must be a good one, and returns what it printed.
fn printed_by(program: &mut Process) -> String {
    let ended = program.output().unwrap();
    assert!(ended.status.success(), "{program:?}: {ended:?}");
    String::from_utf8(ended.stdout).unwrap().trim().to_owned()
}

/// Returns a run of the program that gets `PATH` from the environment, and git settings that are empty.
fn shielded(program: impl AsRef<OsStr>) -> Process {
    let mut run = Process::new(program);
    run.env_clear()
        .env("PATH", env::var_os("PATH").unwrap_or_default())
        .env("GIT_CONFIG_GLOBAL", "/dev/null")
        .env("GIT_CONFIG_NOSYSTEM", "1");
    run
}

#[test]
fn a_build_gets_the_release_tag_or_what_else_tells_it_apart() {
    let folder = Path::new(env!("CARGO_TARGET_TMPDIR")).join("version");
    if folder.exists() {
        fs::remove_dir_all(&folder).unwrap();
    }
    let (source, unpacked) = (folder.join("source"), folder.join("unpacked"));
    fs::create_dir_all(source.join("rust")).unwrap();
    fs::create_dir_all(&unpacked).unwrap();
    let repository = Path::new(env!("CARGO_MANIFEST_DIR")).join("..");
    for file in [".gitattributes", "rust/archived-version"] {
        fs::copy(repository.join(file), source.join(file)).unwrap();
    }
    let script = folder.join("build-script");
    printed_by(
        Process::new("rustc")
            .args(["--edition=2024", "-o"])
            .arg(&script)
            .arg(repository.join("rust/build.rs")),
    );
    let told_of = |top: &Path, start: &str| {
        let told = printed_by(shielded(&script).env("CARGO_MANIFEST_DIR", top.join("rust")));
        let mut lines = told.lines();
        let value = lines.find_map(|line| line.strip_prefix(start));
        value.unwrap().to_owned()
    };
    let version_of = |top: &Path| told_of(top, "cargo::rustc-env=TENTER_VERSION=");
    let commit_of = |top: &Path| told_of(top, "cargo::rustc-env=TENTER_COMMIT=");
    let git = |arguments: &[&str]| {
        printed_by(
            shielded("git")
                .args(["-c", "user.name=You", "-c", "user.email=you@example.com"])
                .args(arguments)
                .current_dir(&source),
        )
    };
    let version_of_archive = || {
        git(&["archive", "--output=../source.tar", "HEAD"]);
        printed_by(
            Process::new("tar")
                .arg("-xf")
                .arg(folder.join("source.tar"))
                .arg("-C")
                .arg(&unpacked),
        );
        version_of(&unpacked)
    };

    assert_eq!(
        version_of(&source),
        "of an unknown version, built without git"
    );
    assert_eq!(commit_of(&source), "");

    git(&["init", "--quiet"]);
    git(&["add", "."]);
    git(&["commit", "--quiet", "--message=first"]);
    let first = git(&["rev-parse", "--short", "HEAD"]);
    assert_eq!(version_of(&source), first);
    assert_eq!(version_of_archive(), first);
    let whole = git(&["rev-parse", "HEAD"]);
    assert_eq!(commit_of(&source), whole);
    assert_eq!(commit_of(&unpacked), whole);

    git(&["tag", "--annotate", "--message=release", "v1.3.0"]);
    assert_eq!(version_of(&source), "v1.3.0");
    assert_eq!(version_of_archive(), "v1.3.0");

    fs::write(source.join(".gitattributes"), "").unwrap();
    assert_eq!(version_of(&source), "v1.3.0-dirty");

    git(&["commit", "--quiet", "--all", "--message=second"]);
    let commit = git(&["rev-parse", "--short", "HEAD"]);
    assert_eq!(version_of(&source), format!("v1.3.0-1-g{commit}"));
    fs::remove_dir_all(&folder).unwrap();
}
