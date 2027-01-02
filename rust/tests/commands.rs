//! Tests the one table of the commands of tenter, the index and the scripts for completion that are made from it,
//! and the version that a build of tenter gets.

use std::env;
use std::ffi::OsStr;
use std::fs;
use std::path::Path;
use std::process::Command as Process;

use clap::{Command, CommandFactory};
use tenter::cli::commands::CommandLine;

/// Returns what tenter prints for the words, which must be right.
fn tenter(words: &[&str]) -> String {
    printed_by(Process::new(env!("CARGO_BIN_EXE_tenter")).args(words))
}

/// Returns every command below the one given, each with the names that lead to it, without that of tenter.
fn all_below<'a>(command: &'a Command, before: &str) -> Vec<(String, &'a Command)> {
    let below = command.get_subcommands();
    let below = below.flat_map(|one| {
        let name = format!("{before}{}", one.get_name());
        let further = all_below(one, &format!("{name} "));
        [(name, one)].into_iter().chain(further)
    });
    below.collect()
}

#[test]
fn every_command_and_option_has_a_line_and_is_in_every_script_and_the_index() {
    let scripts = ["bash", "zsh", "fish"].map(|shell| (shell, tenter(&["completion", shell])));
    let index = tenter(&["help", "index"]);
    let is_in = |script: &str, name: &str| {
        let is_sign = |sign: char| !sign.is_ascii_alphanumeric() && sign != '-';
        script
            .split(is_sign)
            .any(|word| word.trim_start_matches('-') == name)
    };
    let table = CommandLine::command();
    table.clone().debug_assert();
    let all = all_below(&table, "");
    assert!(all.iter().any(|(path, _)| path == "completion fish"));
    for (path, command) in all {
        let about = command.get_long_about().unwrap().to_string();
        assert!(about.contains('\n'), "{path} has no longer text");
        let indent = "  ".repeat(path.split(' ').count() - 1);
        let starts = [format!("{indent}- `{path}`"), format!("{indent}- `{path} ")];
        let row = index
            .lines()
            .find(|row| starts.iter().any(|start| row.starts_with(start)));
        let row = row.unwrap_or_else(|| panic!("the index has no {path}"));
        let is_for_tents = ["ask", "outside"].contains(&path.as_str());
        assert_eq!(row.contains("only in a tent"), is_for_tents, "{row}");
        let options = command.get_arguments().filter_map(|option| {
            let name = option.get_long()?;
            assert!(row.contains(&format!("--{name}")), "{row}: no {name}");
            Some((name, option.get_help()))
        });
        let named = [(command.get_name(), command.get_about())];
        for (name, line) in named.into_iter().chain(options) {
            let line = line.unwrap().to_string();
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

    // Cargo runs the script again only for what it names, so a given commit must leave git's files out.
    let given = "0123456789abcdef0123456789abcdef01234567";
    let told = printed_by(
        shielded(&script)
            .env("CARGO_MANIFEST_DIR", source.join("rust"))
            .env("TENTER_GIVEN_COMMIT", given),
    );
    let want = [
        "cargo::rerun-if-env-changed=TENTER_GIVEN_COMMIT",
        &format!("cargo::rustc-env=TENTER_VERSION=of the given commit {given}"),
        &format!("cargo::rustc-env=TENTER_COMMIT={given}"),
    ];
    assert_eq!(told.lines().collect::<Vec<_>>(), want);
    fs::remove_dir_all(&folder).unwrap();
}
