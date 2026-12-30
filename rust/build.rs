//! Finds the version of the source that `tenter` is built from, and hands it to the compiler as `TENTER_VERSION`.
//! It is the release tag, or the last one with the commit after it, and `-dirty` ends it when a file was changed.
//! `TENTER_COMMIT` gets the full name of the commit, and is empty when that is not known.

use std::env;
use std::fs;
use std::path::Path;
use std::process::Command;

/// What the program is built from, seen from the top folder of the repository.
const BUILT_FROM: [&str; 4] = ["rust", ".cargo", "Cargo.toml", "Cargo.lock"];

/// The files and folders of git that change with the commit that is checked out, or with a tag.
const CHANGE_WITH_VERSION: [&str; 5] =
    ["HEAD", "logs/HEAD", "refs/tags", "packed-refs", "reftable"];

/// The file that `git archive` writes the version in, seen from the top folder of the repository.
const ARCHIVED_VERSION: &str = "rust/archived-version";

/// What stands in place of a version that is not known.
const UNKNOWN_VERSION: &str = "of an unknown version, built without git";

/// Tells Cargo the version, and when to look for it again.
fn main() {
    let package = env::var_os("CARGO_MANIFEST_DIR").expect("Cargo sets it for each build script");
    let top = Path::new(&package).join("..");
    for path in BUILT_FROM {
        println!("cargo::rerun-if-changed={}", top.join(path).display());
    }
    // Cargo would build anew each time for a path that is missing.
    let in_git = |name| {
        let path = ask_git(&top, &["rev-parse", "--git-path", name]).map(|path| top.join(path));
        path.filter(|path| path.exists())
    };
    // Without reflogs, a commit shows only in the file of its branch.
    let branches = match in_git("logs/HEAD") {
        Some(_) => None,
        None => in_git("refs/heads"),
    };
    let changing = CHANGE_WITH_VERSION.into_iter().filter_map(in_git);
    for path in changing.chain(branches) {
        println!("cargo::rerun-if-changed={}", path.display());
    }
    let describe = [
        "describe",
        "--tags",
        "--match=v[0-9]*",
        "--always",
        "--dirty",
    ];
    let version = ask_git(&top, &describe)
        .or_else(|| archived(&top, |_| true))
        .unwrap_or_else(|| UNKNOWN_VERSION.to_owned());
    println!("cargo::rustc-env=TENTER_VERSION={version}");
    // Git can name the commit of another repository that an archive was committed to.
    let commit = archived(&top, is_full_commit)
        .or_else(|| ask_git(&top, &["rev-parse", "HEAD"]))
        .unwrap_or_default();
    println!("cargo::rustc-env=TENTER_COMMIT={commit}");
}

/// Returns the line that git answers about the repository in the folder, and nothing when it gives none.
fn ask_git(top: &Path, arguments: &[&str]) -> Option<String> {
    let answer = Command::new("git")
        // Without this, git would answer for a repository further out that the source was unpacked in.
        .arg("--git-dir=.git")
        .args(arguments)
        .current_dir(top)
        .output()
        .ok()?;
    let line = String::from_utf8(answer.stdout).ok()?.trim().to_owned();
    (answer.status.success() && !line.is_empty()).then_some(line)
}

/// Returns the first line that `git archive` wrote in the source and that `is_wanted` takes,
/// and nothing when the source comes from elsewhere.
fn archived(top: &Path, is_wanted: fn(&str) -> bool) -> Option<String> {
    let written = fs::read_to_string(top.join(ARCHIVED_VERSION)).ok()?;
    // A line that git did not fill in begins with `$`, or with `%` when git does not know what it asks for.
    let mut lines = written.lines().map(str::trim);
    let line =
        lines.find(|line| !line.is_empty() && !line.starts_with(['$', '%']) && is_wanted(line));
    line.map(str::to_owned)
}

/// Reports whether the line is the full name of a commit.
fn is_full_commit(line: &str) -> bool {
    const SHORTEST: usize = 40;
    line.len() >= SHORTEST && line.bytes().all(|byte| byte.is_ascii_hexdigit())
}
