//! Which folders count as repositories, worktrees and submodules, on what the real git makes.

use std::env;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::fs::symlink;
use std::path::{Path, PathBuf};
use std::process::{self, Command};

use rustix::fs::{CWD, Mode, mkfifoat};
use tenter_tent::repositories::{
    Checkout, around, checkouts, repository, submodule, top_folder, worktree,
};

/// The names of the git folder and of the common folder that a folder is known with.
type Known<'a> = Option<(&'a str, &'a str)>;

/// Runs git in the folder, without the settings of the user or the machine.
fn git(folder: &Path, arguments: &[&str]) {
    let ended = Command::new("git")
        .args(["-c", "protocol.file.allow=always"])
        .args(arguments)
        .current_dir(folder)
        .env_clear()
        .env("PATH", env::var_os("PATH").unwrap_or_default())
        .env("HOME", folder)
        .env("GIT_CONFIG_NOSYSTEM", "1")
        .env("GIT_AUTHOR_NAME", "me")
        .env("GIT_AUTHOR_EMAIL", "me@example.com")
        .env("GIT_COMMITTER_NAME", "me")
        .env("GIT_COMMITTER_EMAIL", "me@example.com")
        .output()
        .expect("git can be started");
    assert!(ended.status.success(), "git {arguments:?}: {ended:?}");
}

/// Makes an empty folder for the test, whose path holds no link.
/// It lies in the system's temporary folder, since every folder in the build folder can lie in a repository.
fn empty_folder() -> PathBuf {
    let folder = env::temp_dir().join(format!("tenter-repositories-{}", process::id()));
    match fs::remove_dir_all(&folder) {
        Err(error) if error.kind() != ErrorKind::NotFound => panic!("{error}"),
        _ => {}
    }
    fs::create_dir_all(&folder).expect("the folder can be made");
    folder.canonicalize().expect("the folder was just made")
}

/// Checks which checkout is found around a folder that lies below the top of one, and below none.
fn assert_finds_the_checkout_around(base: &Path, module: &str) {
    let at = |name: &str| base.join(name);
    let in_main = format!("main/{module}");
    let main_module = format!("main/.git/modules/{module}");
    let cases: [(String, Known, &str); 3] = [
        (
            "main/deep/down".into(),
            Some(("main/.git", "main/.git")),
            "main",
        ),
        (
            format!("{in_main}/deep"),
            Some((&main_module, &main_module)),
            &in_main,
        ),
        ("plain/deep".into(), None, ""),
    ];
    for (name, known, top) in cases {
        fs::create_dir_all(at(&name)).unwrap();
        let want = known.map(|(git_folder, common_folder)| Checkout {
            folder: Some(at(top)),
            git_folder: at(git_folder),
            common_folder: at(common_folder),
        });
        assert_eq!(around(&at(&name)), want, "around {name}");
    }
}

/// Puts what git cannot safely read in the place of files of `main`, which its worktree `tree` shares.
fn assert_refuses_files_that_git_cannot_read(base: &Path) {
    let main = repository(&base.join("main")).expect("main is a repository");
    let tree = worktree(&base.join("tree")).expect("tree is a worktree");
    assert_eq!(main.check_files(), Ok(()), "main as git made it");
    assert_eq!(tree.check_files(), Ok(()), "tree as git made it");

    let refused = |name: &str, reason: &str| {
        let path = base.join("main/.git").join(name);
        Err(format!("{} {reason}", path.display()).into_bytes())
    };
    let pipe = base.join("main/.git/config.worktree");
    mkfifoat(CWD, &pipe, Mode::from_raw_mode(0o644)).unwrap();
    assert_eq!(
        tree.check_files(),
        refused("config.worktree", "must be an ordinary file")
    );
    fs::remove_file(&pipe).unwrap();

    let link = base.join("main/.git/packed-refs");
    symlink("HEAD", &link).unwrap();
    assert_eq!(
        main.check_files(),
        refused("packed-refs", "must be an ordinary file")
    );
    fs::remove_file(&link).unwrap();

    fs::write(base.join("main/.git/config"), vec![b'\n'; 1_048_577]).unwrap();
    assert_eq!(
        main.check_files(),
        refused("config", "holds more than 1048576 bytes")
    );
}

#[test]
fn knows_only_what_git_made() {
    let base = empty_folder();
    let at = |name: &str| base.join(name);
    let text = |name: &str| {
        let path = at(name).into_os_string();
        path.into_string().expect("the path is UTF-8")
    };
    for name in ["lib", "main", "false", "pipe", "plain/deep"] {
        fs::create_dir_all(at(name)).unwrap();
    }
    // Git writes the name of the submodule's folder in quotes, since # and ; would begin a comment.
    let module = "in #1; \"x\"";
    let in_main = format!("main/{module}");
    let in_tree = format!("tree/{module}");
    git(&at("lib"), &["init", "-q"]);
    git(
        &at("lib"),
        &["commit", "-q", "--allow-empty", "-m", "first"],
    );
    git(&at("main"), &["init", "-q"]);
    git(
        &at("main"),
        &["submodule", "--quiet", "add", &text("lib"), module],
    );
    git(&at("main"), &["commit", "-q", "-m", "first"]);
    git(&at("main"), &["worktree", "add", "-q", &text("tree")]);
    git(&at("tree"), &["submodule", "--quiet", "update", "--init"]);
    git(&base, &["clone", "-q", "--bare", &text("main"), "bare.git"]);
    let inner = text("bare.git/inner");
    git(
        &at("bare.git"),
        &["worktree", "add", "-q", &inner, "-b", "inner"],
    );
    git(
        &at(&in_main),
        &["worktree", "add", "-q", &text("module-tree")],
    );
    let leads_to_tree = format!("gitdir: {}\n", text("main/.git/worktrees/tree"));
    fs::write(at("false/.git"), leads_to_tree).unwrap();
    mkfifoat(CWD, at("pipe/.git"), Mode::from_raw_mode(0o644)).unwrap();

    let main_module = format!("main/.git/modules/{module}");
    let tree_module = format!("main/.git/worktrees/tree/modules/{module}");
    let module_tree = format!("{main_module}/worktrees/module-tree");
    let git_folders = [at("main/.git"), at("main/.git/worktrees/tree")];
    // Each folder has the git folder and the common folder it is known with, when it is known, and its top folder.
    let cases: [(&str, Known, &str); 11] = [
        ("main", Some(("main/.git", "main/.git")), "main"),
        (
            "tree",
            Some(("main/.git/worktrees/tree", "main/.git")),
            "main",
        ),
        (&in_main, Some((&main_module, &main_module)), &in_main),
        (&in_tree, Some((&tree_module, &tree_module)), &in_tree),
        ("module-tree", Some((&module_tree, &main_module)), &in_main),
        (
            "bare.git/inner",
            Some(("bare.git/worktrees/inner", "bare.git")),
            "bare.git",
        ),
        ("bare.git", None, "bare.git"),
        ("bare.git/refs", None, "bare.git"),
        ("false", None, "false"),
        ("pipe", None, "pipe"),
        ("plain/deep", None, "plain/deep"),
    ];
    for (name, known, top) in cases {
        let folder = at(name);
        let got = repository(&folder)
            .or_else(|| worktree(&folder))
            .or_else(|| submodule(&folder, &git_folders));
        let want = known.map(|(git_folder, common_folder)| Checkout {
            folder: Some(folder.clone()),
            git_folder: at(git_folder),
            common_folder: at(common_folder),
        });
        assert_eq!(got, want, "{name}");
        assert_eq!(top_folder(&folder), at(top), "top folder of {name}");
    }
    assert_eq!(
        submodule(&at(&in_main), &[at("lib/.git")]),
        None,
        "a submodule of a repository that is not given"
    );
    assert_eq!(checkouts(&at("main/.git")), [at("tree")]);
    assert_finds_the_checkout_around(&base, module);
    assert_refuses_files_that_git_cannot_read(&base);
    fs::remove_dir_all(&base).expect("the folder can be removed");
}
