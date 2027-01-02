//! Which requests the git doorman takes and in which checkout, the rooms that it runs git in,
//! which tents it serves as a part of the camp daemon, and what the program clears up after a killed daemon.

mod daemons;
mod lists;
mod tents;

use std::collections::BTreeMap;
use std::env;
use std::fs::{self, File, Permissions, TryLockError};
use std::io;
use std::os::fd::{AsFd, AsRawFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{MetadataExt, PermissionsExt, symlink};
use std::os::unix::net::UnixStream;
use std::os::unix::process::ExitStatusExt;
use std::path::{Path, PathBuf};
use std::process::{Child, Command};
use std::sync::{Arc, Mutex, mpsc};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use rustix::process::{Pid, Signal, kill_process};
use serde_json::{Value, from_value, json};
use tenter::camp::process::start_time;
use tenter::doors::door::calling::{Call, Failed, Input};
use tenter::doors::door::waiting::Ends;
use tenter::doors::git_door::doorman::clear_killed;
use tenter::doors::git_door::doorman::commands::{MOST_PASSED_ON, Tent, carry_out};
use tenter::doors::git_door::doorman::git_names::git_names;
use tenter::doors::git_door::doorman::judge::find_checkout;
use tenter::doors::git_door::doorman::maker::Maker;
use tenter::doors::git_door::doorman::pathspecs::{read_pathspec, written_of};
use tenter::doors::git_door::doorman::request::read_request;
use tenter::doors::git_door::doorman::rooms::{Asking, Changes, Noting, Room, Run, Stores};
use tenter::doors::git_door::doorman::settings::Purpose;
use tenter::doors::git_door::doorman::your_settings::Reader;
use tenter::repositories::{repository, worktree};

use daemons::{Daemon, LiveTent, answer_on, ask_to_serve, connect, install_script};
use lists::{place, raw, right_list};
use tents::{PART, Project, TENTER};

/// Returns a request of the form that is taken, with these fields.
fn request(fields: Value) -> Vec<u8> {
    let mut request = json!({"version": 1, "folder": raw("/p")});
    for (name, value) in fields.as_object().unwrap() {
        request[name] = value.clone();
    }
    request.to_string().into_bytes()
}

#[test]
fn takes_only_the_requests_that_it_knows() {
    let commit = |options: &[&str], paths: &[&str]| {
        let paths: Vec<Value> = paths.iter().map(raw).collect();
        request(
            json!({"command": "commit", "message": raw("m"), "options": options, "paths": paths}),
        )
    };
    let excluding = vec![raw(format!(":!{}", "a".repeat(60_000))); 9];
    // What is taken says whether it contradicts itself.
    let cases: Vec<(&str, Vec<u8>, Result<bool, &str>)> = vec![
        (
            "cut off",
            b"{\"version\":1".to_vec(),
            Err("the request is cut off or has no known form"),
        ),
        (
            "another version, whose rest has another form",
            b"{\"version\":2,\"folder\":5}".to_vec(),
            Err("the git doorman is of another version of tenter than this tent"),
        ),
        (
            "no version",
            b"{}".to_vec(),
            Err("the git doorman is of another version of tenter than this tent"),
        ),
        (
            "another form",
            request(json!({"paths": 3})),
            Err("the request has no known form"),
        ),
        (
            "too long",
            vec![b' '; (4 << 20) + 1],
            Err("the request holds more than 4194304 bytes"),
        ),
        (
            "another command",
            request(json!({"command": "fetch"})),
            Err("the git doorman takes no command fetch"),
        ),
        (
            "a push of the checked-out branch",
            request(json!({"command": "push"})),
            Ok(false),
        ),
        (
            "a push with force",
            request(json!({"command": "push", "options": ["--force"]})),
            Err("does not take git push --force"),
        ),
        (
            "a push to an address",
            request(json!({"command": "push", "paths": [raw("https://example.com/a")]})),
            Err("git push takes no paths"),
        ),
        (
            "an option of the other command",
            request(json!({"command": "add", "options": ["--only"]})),
            Err("the git doorman does not take git add --only: it takes --all, --update"),
        ),
        (
            "a zero byte",
            request(json!({"command": "add", "paths": [raw("a\0")]})),
            Err("a path holds a zero byte"),
        ),
        (
            "a long path",
            request(json!({"command": "add", "paths": [raw("a".repeat(65_537))]})),
            Err("a path holds more than 65536 bytes"),
        ),
        (
            "much that excludes",
            request(json!({"command": "add", "paths": excluding})),
            Err("the paths that exclude take more than 524288 bytes"),
        ),
        (
            "a path that goes by attributes",
            request(json!({"command": "add", "paths": [raw(":(attr:-filter)")]})),
            Err("git add does not take :(attr:-filter)"),
        ),
        (
            "a removal with a commit",
            request(json!({"command": "rm", "source": raw("HEAD"), "paths": [raw("a")]})),
            Err("git rm takes no commit"),
        ),
        (
            "a reset to a commit",
            request(json!({"command": "reset", "options": ["--hard"], "source": raw("HEAD")})),
            Ok(false),
        ),
        (
            "a reset of all with paths",
            request(json!({"command": "reset", "options": ["--hard"], "paths": [raw("a")]})),
            Err("does not take git reset --hard: it takes --quiet"),
        ),
        (
            "two kinds of reset",
            request(json!({"command": "reset", "options": ["--hard", "--soft"]})),
            Err("git reset takes only one of"),
        ),
        (
            "a checkout of a branch",
            request(json!({"command": "checkout", "source": raw("main")})),
            Ok(false),
        ),
        (
            "a branch of another worktree",
            request(json!({
                "command": "switch", "options": ["--ignore-other-worktrees"], "source": raw("main")
            })),
            Err("does not take git switch --ignore-other-worktrees"),
        ),
        (
            "a switch with paths",
            request(json!({"command": "switch", "source": raw("main"), "paths": [raw("a")]})),
            Err("git switch takes no paths"),
        ),
        (
            "a removal of a branch",
            request(json!({"command": "branch", "options": ["-D"], "new_name": raw("main")})),
            Err("does not take git branch -D"),
        ),
        (
            "a new name for a removal of files",
            request(json!({"command": "rm", "new_name": raw("a"), "paths": [raw("a")]})),
            Err("git rm takes no new name"),
        ),
        (
            "a merge that could make a commit",
            request(json!({"command": "merge", "source": raw("main")})),
            Err("git merge needs --ff-only"),
        ),
        (
            "a cleaning that reaches into other repositories",
            request(json!({"command": "clean", "options": ["--force", "--force"]})),
            Err("git clean takes -f only once"),
        ),
        (
            "a restore from a commit",
            request(json!({
                "command": "restore", "options": ["--staged"], "source": raw("HEAD"), "paths": [raw("a")]
            })),
            Ok(false),
        ),
        (
            "a commit without a message",
            request(json!({"command": "commit"})),
            Err("give it with -m"),
        ),
        (
            "a dry commit without a message",
            request(json!({"command": "commit", "options": ["--dry-run"]})),
            Ok(false),
        ),
        (
            "empty lists as an older shim writes them",
            request(json!({
                "command": "add", "options": null, "paths": null, "message": null, "unknown": 1
            })),
            Ok(false),
        ),
        ("all and paths", commit(&["--all"], &["a"]), Ok(true)),
        (
            "include and only",
            commit(&["--include", "--only"], &["a"]),
            Ok(true),
        ),
        (
            "all and include",
            commit(&["--all", "--include"], &[]),
            Ok(true),
        ),
        ("only with paths", commit(&["--only"], &["a"]), Ok(false)),
        (
            "an add of all with paths",
            request(json!({"command": "add", "options": ["--all"], "paths": [raw("a")]})),
            Ok(false),
        ),
    ];
    for (name, content, want) in cases {
        let got = read_request(content.as_slice())
            .map(|taken| taken.contradicts_itself())
            .map_err(|words| String::from_utf8(words).unwrap());
        match (got, want) {
            (Err(got), Err(want)) => assert!(got.contains(want), "{name}: {got}"),
            (got, want) => assert_eq!(got, want.map_err(str::to_owned), "{name}"),
        }
    }
}

#[test]
fn reads_the_paths_of_a_request_as_git_does() {
    // The text, the signs that hold (from the top, excluding, literal, odd), the fixed part and whether it is all.
    type Case = (
        &'static [u8],
        &'static [u8],
        &'static str,
        &'static [u8],
        bool,
    );
    let cases: &[Case] = &[
        (b"a/b", b"a/b", "", b"/p/in/a/b", true),
        (b":/a", b"a", "top", b"/p/in/a", true),
        (b":!a", b"a", "exclude", b"/p/in/a", true),
        (b":^/a", b"a", "top exclude", b"/p/in/a", true),
        (b":/!:a", b"a", "top exclude", b"/p/in/a", true),
        (b":(top,exclude)a", b"a", "top exclude", b"/p/in/a", true),
        (b":(literal)a/*", b"a/*", "literal", b"/p/in/a/*", true),
        (b":(glob)a/*b/c", b"a/*b/c", "", b"/p/in/a", false),
        (b":(icase)a", b"a", "odd", b"/p/in/a", true),
        (b":(top", b"", "top", b"/p/in", true),
        (b"*.txt", b"*.txt", "", b"/p/in", false),
        (b"a/b/c?", b"a/b/c?", "", b"/p/in/a/b", false),
        (b"/q/../r", b"/q/../r", "", b"/r", true),
        (b"\xff/[x", b"\xff/[x", "", b"/p/in/\xff", false),
    ];
    for &(written, text, signs, fixed, is_whole) in cases {
        let name = written.escape_ascii();
        let spec = read_pathspec(written);
        let held = [
            ("top", spec.is_from_top),
            ("exclude", spec.excludes),
            ("literal", spec.is_literal),
            ("odd", spec.is_odd),
        ];
        let held: Vec<&str> = held.iter().filter(|one| one.1).map(|one| one.0).collect();
        assert_eq!(spec.text, text, "{name}");
        assert_eq!(held.join(" "), signs, "{name}");
        let (path, got_whole) = spec.fixed_part(Path::new("/p/in"));
        assert_eq!(path.as_os_str().as_bytes(), fixed, "{name}");
        assert_eq!(got_whole, is_whole, "{name}");
        assert_eq!(written_of(&[spec]), [written], "{name}");
    }
}

/// Runs git in the folder, without the settings of the user or the machine.
fn git(folder: &Path, arguments: &[&str]) {
    let ended = Command::new("git")
        .args(["-c", "user.name=me", "-c", "user.email=me@example.com"])
        .args(arguments)
        .current_dir(folder)
        .env_clear()
        .env("PATH", env::var_os("PATH").unwrap_or_default())
        .env("HOME", folder)
        .env("GIT_CONFIG_NOSYSTEM", "1")
        .output()
        .expect("git can be started");
    assert!(ended.status.success(), "git {arguments:?}: {ended:?}");
}

/// Returns a finished list in its JSON form, with these places and repositories in the folder.
/// A place that was decided names line 3 of `policy`, and a later place of a path takes the place of an earlier one.
/// A repository with an empty folder has no files checked out.
fn finished(base: &Path, places: &[(&str, &str)], repositories: &[(&str, &str, &str)]) -> Value {
    let path = |name: &str| raw(base.join(name).as_os_str().as_bytes());
    let mut list = right_list()["finished"].take();
    let mut kept: Vec<(&str, &str)> = Vec::new();
    for &(name, kind) in places {
        kept.retain(|one| one.0 != name);
        kept.push((name, kind));
    }
    list["places"] = kept
        .iter()
        .map(|&(name, kind)| {
            let (kind, is_decided) = match kind.strip_suffix(" decided") {
                Some(kind) => (kind, true),
                None => (kind, false),
            };
            let mut place = place(base.join(name).as_os_str().as_bytes(), kind);
            if is_decided {
                place["decider"] = json!({"file": raw("policy"), "line": 3});
            }
            place
        })
        .collect();
    list["repositories"] = repositories
        .iter()
        .map(|&(folder, git_folder, common_folder)| {
            json!({
                "folder": (!folder.is_empty()).then(|| path(folder)),
                "git_folder": path(git_folder),
                "common_folder": path(common_folder),
                "narrowed_by_write": folder == "narrowed",
            })
        })
        .collect();
    list
}

#[test]
fn finds_the_checkout_that_the_tent_may_change() {
    let project = Project::new("doorman-checkouts");
    let base = &project.around;
    for name in [
        "main",
        "main/inner",
        "origin",
        "read-only",
        "narrowed",
        "unlocked",
        "other",
    ] {
        fs::create_dir_all(base.join(name)).unwrap();
        git(&base.join(name), &["init", "-q"]);
    }
    git(
        &base.join("origin"),
        &["commit", "-q", "--allow-empty", "-m", "first"],
    );
    for tree in ["tree", "replaced"] {
        let tree = format!("../{tree}");
        git(
            &base.join("origin"),
            &["worktree", "add", "-q", "--detach", &tree],
        );
    }
    fs::remove_file(base.join("replaced/.git")).unwrap();
    git(&base.join("replaced"), &["init", "-q"]);
    for name in [
        "main/deep",
        "main/inner/deep",
        "main/made/sub",
        "main/apart/deep",
    ] {
        fs::create_dir_all(base.join(name)).unwrap();
    }
    git(
        &base.join("main/apart"),
        &["init", "-q", "--separate-git-dir", "../../store"],
    );
    fs::write(base.join("main/made/.git"), "").unwrap();
    // The path goes through a folder that is not there, which the answer must not tell.
    fs::create_dir(base.join("main/false")).unwrap();
    let written = format!("gitdir: {}/absent/../store\n", base.to_str().unwrap());
    fs::write(base.join("main/false/.git"), written).unwrap();
    symlink(base.join("main"), base.join("link")).unwrap();
    // A submodule and a worktree that were made since the tent started, as git writes them with relative paths.
    for (name, written) in [
        ("main/fresh", "modules/fresh"),
        ("main/late", "worktrees/late"),
    ] {
        fs::create_dir(base.join(name)).unwrap();
        fs::write(
            base.join(name).join(".git"),
            format!("gitdir: ../.git/{written}\n"),
        )
        .unwrap();
    }
    fs::create_dir_all(base.join("main/.git/worktrees/late")).unwrap();
    let record = "../../../late/.git\n";
    fs::write(base.join("main/.git/worktrees/late/gitdir"), record).unwrap();
    // A record behind a link, which leads to a folder that no line of the list opens.
    fs::create_dir(base.join("hidden")).unwrap();
    fs::write(base.join("hidden/gitdir"), "../../../linked/.git\n").unwrap();
    symlink(base.join("hidden"), base.join("main/.git/worktrees/linked")).unwrap();
    fs::create_dir(base.join("main/linked")).unwrap();
    let written = "gitdir: ../.git/worktrees/linked\n";
    fs::write(base.join("main/linked/.git"), written).unwrap();

    let places = [
        ("main", "write"),
        ("main/.git", "locked"),
        ("main/inner/.git", "locked"),
        ("main/apart/.git", "locked"),
        ("main/false/.git", "locked"),
        ("store", "locked"),
        ("tree", "write"),
        ("tree/.git", "locked"),
        ("replaced", "write"),
        ("replaced/.git", "locked"),
        ("read-only", "read decided"),
        ("narrowed", "read"),
        ("unlocked", "write"),
        ("other", "read"),
        ("link", "read"),
    ];
    let own = |name: &'static str, git_folder: &'static str| (name, git_folder, git_folder);
    let repositories = [
        own("main", "main/.git"),
        own("main/inner", "main/inner/.git"),
        ("tree", "origin/.git/worktrees/tree", "origin/.git"),
        ("replaced", "origin/.git/worktrees/replaced", "origin/.git"),
        own("read-only", "read-only/.git"),
        own("narrowed", "narrowed/.git"),
        own("unlocked", "unlocked/.git"),
        own("", "store"),
    ];

    const UNKNOWN: &str = " lies in no repository that was there when this tent started";
    const CHANGED: &str =
        "when this tent started: someone outside must look at it and start a new tent";
    let unknown = |folder: &str| Err(format!("@/{folder}{UNKNOWN}"));
    // The place that the case adds, the folder asked about, and the top folder or the refusal,
    // in which `@` stands for the folder around all.
    type Case<'a> = (Option<(&'a str, &'a str)>, &'a str, Result<&'a str, String>);
    let shared = |kind| Some(("origin/.git", kind));
    let cases: Vec<Case> = vec![
        (None, "main/deep", Ok("main")),
        (None, "main/inner/deep", Ok("main/inner")),
        (shared("read"), "tree", Ok("tree")),
        (
            None,
            "read-only",
            Err("@/read-only is not open for writing in this tent: policy:3 decides".into()),
        ),
        (
            None,
            "narrowed",
            Err("@/narrowed is not open for writing in this tent: tenter run --write does not name it".into()),
        ),
        (
            None,
            "unlocked",
            Err("@/unlocked is not locked in this tent, so the git doorman does not use it".into()),
        ),
        (
            None,
            "tree",
            Err("the git folder @/origin/.git/worktrees/tree is not open in this tent: \
                 no line of the policy opens it"
                .into()),
        ),
        (
            shared("closed-folder decided"),
            "tree",
            Err("the git folder @/origin/.git/worktrees/tree is not open in this tent: policy:3 decides".into()),
        ),
        (
            shared("write"),
            "tree",
            Err("the git folder @/origin/.git/worktrees/tree is open for writing in this tent, \
                 so the git doorman does not use it: tenter's own rule decides"
                .into()),
        ),
        (
            shared("read"),
            "replaced",
            Err(format!("the repository in @/replaced is not the one that was there {CHANGED}")),
        ),
        (
            None,
            "main/made/sub",
            Err(format!("@/main/made/.git was not known as a repository {CHANGED}")),
        ),
        (
            None,
            "main/apart/deep",
            Err("@/main/apart/.git leads to the git folder @/store, and the git doorman follows no such file, \
                 since an agent can make one: have the command run outside the tent"
                .into()),
        ),
        (
            None,
            "main/false",
            Err("@/main/false/.git leads to the git folder @/store, and the git doorman follows no such file, \
                 since an agent can make one: have the command run outside the tent"
                .into()),
        ),
        (
            None,
            "main/fresh",
            Err(format!("@/main/fresh/.git was not known as a repository {CHANGED}")),
        ),
        (
            None,
            "main/late",
            Err(format!("@/main/late/.git was not known as a repository {CHANGED}")),
        ),
        (
            None,
            "main/linked",
            Err("@/main/linked/.git leads to the git folder @/main/.git, and the git doorman follows no such file, \
                 since an agent can make one: have the command run outside the tent"
                .into()),
        ),
        (None, "main/.git/refs", Err("@/main/.git/refs lies in a git folder".into())),
        (None, "main/deep/..", unknown("main/deep/..")),
        (None, "link", unknown("link")),
        (None, "main/missing", unknown("main/missing")),
        (None, "other", unknown("other")),
        (None, "origin", unknown("origin")),
    ];
    let around = base.to_str().unwrap();
    for (added, folder, want) in cases {
        let places: Vec<(&str, &str)> = places.into_iter().chain(added).collect();
        let list = finished(base, &places, &repositories).to_string();
        let asked = format!("{around}/{folder}");
        let got = find_checkout(list.as_bytes(), asked.as_bytes())
            .map(|checkout| checkout.folder.unwrap())
            .map_err(|words| String::from_utf8(words).unwrap());
        let want = want
            .map(|top| base.join(top))
            .map_err(|words| words.replace('@', around));
        assert_eq!(got, want, "{folder}");
    }
}

#[test]
fn sees_git_folders_that_were_made_later() {
    let project = Project::new("doorman-names");
    let base = &project.around;
    let make = |folders: &[&str]| {
        for folder in folders {
            fs::create_dir_all(base.join(folder)).unwrap();
        }
    };
    make(&[
        "project/main/.git",
        "project/.vscode",
        "project/library",
        "project/shut",
        "project/hidden",
        "cache/package",
        "cache/mine",
        "project/shut/cache/.vscode",
    ]);
    let places = [
        ("cache", "write"),
        ("project", "write"),
        ("project/.vscode", "write"),
        ("project/library", "read"),
        ("project/shut", "closed-folder"),
        ("project/shut/cache", "write"),
    ];
    let list = finished(base, &places, &[]).to_string();
    make(&[
        "project/new/.git/deep/.git",
        "project/library/.git",
        "project/shut/.git",
        "cache/package/.git",
        "project/shut/cache/deep/.git",
    ]);
    let hidden = base.join("project/hidden");
    fs::set_permissions(&hidden, Permissions::from_mode(0o0)).unwrap();
    let got = git_names(list.as_bytes(), &base.join("project"));
    // The next run can remove the folder only with the right again.
    fs::set_permissions(&hidden, Permissions::from_mode(0o755)).unwrap();
    let mut got = got.unwrap();
    got.sort();
    let want: Vec<PathBuf> = [
        "project/library/.git",
        "project/main/.git",
        "project/new/.git",
        "project/shut/cache/deep/.git",
    ]
    .map(|name| base.join(name))
    .into();
    assert_eq!(got, want);
}

/// What a room could not clear up, as the doorman told it.
type Reports = Arc<Mutex<Vec<String>>>;

/// Makes a project that is a repository with one committed file, and the folder of a camp beside it.
fn repository_beside_a_camp(name: &str) -> Project {
    let project = Project::new(name);
    fs::write(project.folder.join("kept"), "kept\n").unwrap();
    git(&project.folder, &["init", "-q", "-b", "main"]);
    git(&project.folder, &["add", "kept"]);
    git(&project.folder, &["commit", "-q", "-m", "first"]);
    fs::create_dir(project.around.join("camp")).unwrap();
    project
}

/// Returns the rooms for a command in the project, from a tent that can write in it, with these places beside that.
fn rooms(
    project: &Project,
    places: &[(&str, &str)],
    git: &Path,
    bwrap: &Path,
    reports: &Reports,
) -> Result<Room, String> {
    rooms_in(project, &project.folder, &[], places, git, bwrap, reports)
}

/// Does what `rooms` does, for a command that is asked for in the folder and names these paths.
fn rooms_in(
    project: &Project,
    folder: &Path,
    paths: &[&[u8]],
    places: &[(&str, &str)],
    git: &Path,
    bwrap: &Path,
    reports: &Reports,
) -> Result<Room, String> {
    let text = |words: Vec<u8>| String::from_utf8(words).unwrap();
    let own = [
        ("/usr", "read"),
        ("project", "write"),
        ("project/.git", "locked"),
    ];
    let places: Vec<(&str, &str)> = own.iter().chain(places).copied().collect();
    // Each locked `.git` is that of a repository.
    let git_folders = places.iter().filter(|place| place.1 == "locked");
    let repositories: Vec<(&str, &str, &str)> = git_folders
        .filter_map(|&(name, _)| Some((name.strip_suffix("/.git")?, name, name)))
        .collect();
    let mut list = finished(&project.around, &places, &repositories);
    list["home"] = raw("/home/me");
    list["widest"] = json!([place(project.folder.as_os_str().as_bytes(), "write")]);
    let list = list.to_string();
    let camp = project.around.join("camp");
    let maker = Maker::for_tent(Path::new(TENTER), list.as_bytes(), &camp).map_err(text)?;
    let asking = Asking {
        list: list.as_bytes(),
        git,
        bwrap,
        folder,
        paths,
    };
    let reports = Arc::clone(reports);
    let noting = Noting {
        longest: Duration::from_secs(3600),
        report: Arc::new(move |words: &[u8]| {
            let words = String::from_utf8_lossy(words).into_owned();
            reports.lock().unwrap().push(words);
        }),
    };
    // A worktree is the checkout of its own commands; every other folder here is asked about as the project's.
    let checkout = worktree(folder)
        .or_else(|| repository(&project.folder))
        .unwrap();
    Room::new(maker, &asking, checkout, noting).map_err(text)
}

/// Returns a git with these arguments, and the variables that it needs in a room.
fn in_room(project: &Project, arguments: &[&str]) -> Run {
    let path = |path: PathBuf| path.as_os_str().as_bytes().to_vec();
    let environment = [
        ("HOME", b"/home/me".to_vec()),
        ("GIT_DIR", path(project.folder.join(".git"))),
        ("GIT_WORK_TREE", path(project.folder.clone())),
        ("GIT_CONFIG_NOSYSTEM", b"1".to_vec()),
        ("GIT_CONFIG_GLOBAL", b"/dev/null".to_vec()),
    ];
    Run {
        arguments: arguments
            .iter()
            .map(|one| one.as_bytes().to_vec())
            .collect(),
        environment: environment
            .map(|(name, value)| (name.as_bytes().to_vec(), value))
            .into(),
        most: MOST_PASSED_ON,
        ..Run::default()
    }
}

/// Returns the names of what lies in the folder of the camp with the name, and nothing when it is missing.
fn left_in_camp(project: &Project, name: &str) -> Vec<PathBuf> {
    let entries = match fs::read_dir(project.around.join("camp").join(name)) {
        Err(error) if error.kind() == io::ErrorKind::NotFound => return Vec::new(),
        entries => entries.unwrap(),
    };
    entries.map(|entry| entry.unwrap().path()).collect()
}

#[test]
fn answers_questions_in_one_room_and_writes_in_another() {
    let project = repository_beside_a_camp("doorman-rooms");
    let reports = Reports::default();
    // Each room is made at the third try. The first fails as when an update replaces a file,
    // and at the second a place goes away once it is opened, as when a worktree is removed.
    // A repository inside the project goes away with it, once there is one.
    let [failed, removed] = ["failed", "removed"].map(|name| project.around.join(name));
    let inner = project.folder.join("inner");
    let script = format!(
        "if /usr/bin/mkdir '{}' 2>/dev/null; then echo a file is gone >&2; exit 1; fi\n\
         if /usr/bin/mkdir '{}' 2>/dev/null; then\n\
         /usr/bin/rm -rf '{}'\n\
         for place in '{}'/going-*; do /usr/bin/rmdir \"$place\"; break; done; fi\n\
         exec /usr/bin/bwrap \"$@\"",
        failed.display(),
        removed.display(),
        inner.display(),
        project.around.display()
    );
    project.stand_in_for_bwrap("bwrap", &script);
    let (git_path, bwrap) = (Path::new("/usr/bin/git"), project.around.join("bwrap"));
    let going = [
        ("going-1", "read"),
        ("going-2", "read"),
        ("going-3", "read"),
    ];
    for (name, _) in going {
        fs::create_dir(project.around.join(name)).unwrap();
    }
    let mut room = rooms(&project, &going, git_path, &bwrap, &reports).unwrap();
    room.open_questions(None).unwrap();
    let cases: [(&[&str], &str); 2] = [
        (&["rev-parse", "--abbrev-ref", "HEAD"], "main\n"),
        (&["ls-files"], "kept\n"),
    ];
    for (arguments, want) in cases {
        let done = room
            .ask(in_room(&project, arguments), &[], &Ends::default())
            .map_err(|words| String::from_utf8(words).unwrap())
            .unwrap();
        assert_eq!(String::from_utf8_lossy(&done.output), want, "{arguments:?}");
    }

    fs::create_dir(&inner).unwrap();
    git(&inner, &["init", "-q"]);
    room.take_covers(&Ends::default()).unwrap();
    for (name, stores) in [("new", Stores::Nothing), ("newer", Stores::Index)] {
        fs::remove_dir(&failed).unwrap();
        fs::remove_dir(&removed).unwrap();
        fs::write(project.folder.join(name), "new\n").unwrap();
        let add = Run {
            changes: Changes::GitFolder,
            stores,
            ..in_room(&project, &["add", name])
        };
        let done = room
            .run(&add, &Ends::default())
            .map_err(|words| String::from_utf8(words).unwrap())
            .unwrap();
        assert_eq!(done.code, 0, "{}", String::from_utf8_lossy(&done.errors));
        git(&project.folder, &["ls-files", "--error-unmatch", name]);
    }
    assert_eq!(left_in_camp(&project, "commands"), Vec::<PathBuf>::new());
    drop(room);
    assert_eq!(left_in_camp(&project, "rooms"), Vec::<PathBuf>::new());
    assert_eq!(*reports.lock().unwrap(), Vec::<String>::new());
}

#[test]
fn a_room_that_is_cut_off_while_it_is_made_holds_nothing_up() {
    // Each has the script that stands in for bwrap, in which NOTE writes the number of its process and waits,
    // and what is told of that process when it is left. Nothing is told when it is not.
    // The parent of the script is the program that makes the room, which cannot obey once it is stopped.
    const BESIDE: &str = "/usr/bin/sh -c 'NOTE' &\nwait";
    let cases = [
        ("a question", Changes::Nothing, BESIDE.to_owned(), None),
        ("a command", Changes::GitFolder, BESIDE.to_owned(), None),
        (
            "a process that hides",
            Changes::Nothing,
            format!("/usr/bin/setsid {BESIDE}"),
            Some("has not ended after 5s"),
        ),
        (
            "a killed maker that leaves a process",
            Changes::GitFolder,
            format!("kill -STOP $PPID\n{BESIDE}"),
            Some("was killed before it was made"),
        ),
        (
            "a killed maker that leaves nothing",
            Changes::GitFolder,
            "kill -STOP $PPID\nNOTE".to_owned(),
            None,
        ),
    ];
    for (number, (name, changes, script, left_words)) in cases.into_iter().enumerate() {
        let project = Arc::new(repository_beside_a_camp(&format!(
            "doorman-cut-off-{number}"
        )));
        let left = project.around.join("left");
        // The first process of a room lives on in the same way when bwrap is killed before it has set it up.
        let note = format!(
            "echo $$ > \"{0}.new\"; /usr/bin/mv \"{0}.new\" \"{0}\"; exec /usr/bin/sleep 100",
            left.display()
        );
        project.stand_in_for_bwrap("bwrap", &script.replace("NOTE", &note));
        let reports = Reports::default();
        let (tent, tent_lives) = io::pipe().unwrap();
        let (tell, told) = mpsc::channel();
        let (asked_in, room_reports) = (Arc::clone(&project), Arc::clone(&reports));
        // A doorman that hangs must not hang the test.
        thread::spawn(move || {
            let bwrap = asked_in.around.join("bwrap");
            let git_path = Path::new("/usr/bin/git");
            let mut room = rooms(&asked_in, &[], git_path, &bwrap, &room_reports).unwrap();
            if changes == Changes::Nothing {
                room.open_questions(None).unwrap();
            }
            let run = Run {
                changes,
                ..in_room(&asked_in, &["ls-files"])
            };
            let ends = Ends {
                tent: Some(tent.as_fd()),
                ..Ends::default()
            };
            let is_refused = room.run(&run, &ends).is_err();
            drop(room);
            tell.send(is_refused).unwrap();
        });
        let deadline = Instant::now() + Duration::from_secs(60);
        while !left.exists() {
            assert!(Instant::now() < deadline, "{name}: no room was begun");
            thread::sleep(Duration::from_millis(5));
        }
        let process: i32 = fs::read_to_string(&left).unwrap().trim().parse().unwrap();
        drop(tent_lives);
        let is_refused = told.recv_timeout(Duration::from_secs(30));

        let process_folder = PathBuf::from(format!("/proc/{process}"));
        let deadline = Instant::now() + Duration::from_secs(10);
        while left_words.is_none() && process_folder.exists() && Instant::now() < deadline {
            thread::sleep(Duration::from_millis(5));
        }
        let lives = process_folder.exists();
        if lives {
            kill_process(Pid::from_raw(process).unwrap(), Signal::KILL).unwrap();
        }
        assert_eq!(is_refused, Ok(true), "{name}: the doorman does not go on");
        assert_eq!(lives, left_words.is_some(), "{name}");
        let reports = reports.lock().unwrap();
        if let Some(words) = left_words {
            let advice = format!(" and process {process} of it is left: ");
            let is_told = |told: &String| told.contains(words) && told.contains(&advice);
            assert!(reports.iter().any(is_told), "{name}: {reports:?}");
        } else {
            let is_told = |told: &String| told.contains("left") || told.contains("has not ended");
            assert!(!reports.iter().any(is_told), "{name}: {reports:?}");
        }
        for folder in ["commands", "rooms"] {
            assert_eq!(left_in_camp(&project, folder), Vec::<PathBuf>::new());
        }
    }
}

#[test]
fn a_room_shows_another_checkout_only_when_git_may_need_it() {
    let project = repository_beside_a_camp("doorman-other-checkout");
    let around = &project.around;
    write(&around.join("beside/file"), "beside\n");
    write(&around.join("beside/other/file"), "other\n");
    write(&around.join("beside/other/.git/objects/lent"), "of-other\n");
    write(&around.join("beside/next/.git/objects/lent"), "of-next\n");
    write(&around.join("shut/objects/lent"), "of shut\n");
    // The other repository borrows in its turn, once by a relative path and once from what no line opens.
    let shut = around.join("shut/objects");
    write(
        &around.join("beside/other/.git/objects/info/alternates"),
        &format!("# next\n../../../next/.git/objects\n{}\n", shut.display()),
    );
    // These two folders hold nothing but checkouts, one of which is a worktree of the project.
    for name in ["trees/one", "trees/two", "group/three", "group/four"] {
        write(&around.join(name).join("file"), &format!("{name}\n"));
        write(&around.join(name).join(".git/HEAD"), "");
    }
    git(
        &project.folder,
        &["worktree", "add", "-q", "../group/worktree"],
    );
    fs::create_dir(around.join("tools")).unwrap();
    let script = around.join("tools/git");
    // The room lets the script start no process, so it uses only what the shell does itself.
    let content = format!(
        "#!/bin/sh\ncd '{}'\n\
         for file in beside/file beside/other/file beside/other/.git/objects/lent \
         beside/next/.git/objects/lent shut/objects/lent trees/one/file group/three/file group/worktree/kept\n\
         do line=none; read -r line < \"$file\"; echo \"$line\"; done\n\
         for folder in beside trees group; do count=0\n\
         while read -r _ _ _ _ point _; do case \"$point/\" in \"$PWD/$folder/\"*) count=$((count + 1));; esac\n\
         done < /proc/self/mountinfo; echo \"$folder $count\"; done\n",
        around.display()
    );
    install_script(&script, &content);
    let places = [
        ("tools", "read"),
        ("beside", "write"),
        ("beside/other/.git", "locked"),
        ("beside/next/.git", "locked"),
        ("trees", "write"),
        ("trees/one/.git", "locked"),
        ("trees/two/.git", "locked"),
        ("group", "write"),
        ("group/three/.git", "locked"),
        ("group/four/.git", "locked"),
        ("group/worktree/.git", "locked"),
    ];
    let bwrap = Path::new("/usr/bin/bwrap");
    // What is changed first, the folder of the command, a path that it names, in which `@` stands for the folder
    // around all, the first line of each file, and the mounts in each folder.
    let cases = [
        (
            "",
            "project",
            "",
            "beside none none none none none none none",
            "beside 3 trees 1 group 1",
        ),
        (
            "",
            "project",
            ":(exclude)@/trees/*",
            "beside none none none none none none none",
            "beside 3 trees 3 group 4",
        ),
        (
            "",
            "group/worktree",
            "@/group/worktree/kept",
            "beside none none none none none none kept",
            "beside 3 trees 1 group 3",
        ),
        (
            "a relative worktree",
            "project",
            "",
            "beside none none none none none none none",
            "beside 3 trees 3 group 4",
        ),
        // The relative record stays from here on.
        (
            "",
            "group/worktree",
            "",
            "beside none none none none none none kept",
            "beside 3 trees 3 group 3",
        ),
        (
            "lender",
            "project",
            "",
            "beside none of-other of-next none none none none",
            "beside 5 trees 3 group 4",
        ),
        (
            "include.path",
            "project",
            "",
            "beside other of-other of-next none trees/one group/three kept",
            "beside 3 trees 3 group 4",
        ),
    ];
    for (settings, folder, path, files, mounts) in cases {
        match settings {
            "" => {}
            "a relative worktree" => write(
                &project.folder.join(".git/worktrees/worktree/gitdir"),
                "../../../../group/worktree/.git\n",
            ),
            // A quoted line, in which git reads the octal number as the letter o.
            "lender" => write(
                &project.folder.join(".git/objects/info/alternates"),
                "\"../../../beside/\\157ther/.git/objects\"\n",
            ),
            name => git(&project.folder, &["config", name, "../shared"]),
        }
        let reports = Reports::default();
        let asked_in = around.join(folder);
        let path = path.replace('@', around.to_str().unwrap());
        let named = [path.as_bytes()];
        let mut room = rooms_in(
            &project, &asked_in, &named, &places, &script, bwrap, &reports,
        )
        .unwrap();
        room.open_questions(None).unwrap();
        for changes in [Changes::Nothing, Changes::GitFolder] {
            let run = Run {
                changes,
                ..in_room(&project, &[])
            };
            let done = room.run(&run, &Ends::default()).unwrap();
            let output = String::from_utf8_lossy(&done.output);
            let words: Vec<&str> = output.split_whitespace().collect();
            let want = format!("{files} {mounts}");
            let case = format!("{changes:?} in {folder} with {path:?} and {settings:?}");
            assert_eq!(words.join(" "), want, "{case}");
        }
    }
}

#[test]
fn kills_a_git_that_ignores_the_signal_to_end_and_removes_its_lock() {
    let project = repository_beside_a_camp("doorman-stopped");
    let tools = project.around.join("tools");
    fs::create_dir(&tools).unwrap();
    let script = tools.join("git");
    // The room lets the script start no process, so it waits in the shell itself.
    fs::write(
        &script,
        "#!/bin/sh\ntrap '' TERM\ntrue > \"$GIT_DIR/index.lock\"\ntrue > \"$GIT_WORK_TREE/ready\"\n\
         while :; do :; done\n",
    )
    .unwrap();
    fs::set_permissions(&script, Permissions::from_mode(0o755)).unwrap();
    let bwrap = Path::new("/usr/bin/bwrap");
    let lock = project.folder.join(".git/index.lock");
    // Each has the file that only a git which already runs can make.
    let ready = project.folder.join("ready");
    let cases = [
        (Purpose::TheCommand, lock.clone()),
        (Purpose::TheCommandOnFiles, ready.clone()),
        (Purpose::TheCommandOnBoth, ready.clone()),
    ];
    for (purpose, made) in cases {
        let reports = Reports::default();
        let mut room = rooms(&project, &[("tools", "read")], &script, bwrap, &reports).unwrap();
        // The tent ends once git runs.
        let (tent, tent_lives) = io::pipe().unwrap();
        let watched = [lock.clone(), made];
        let ending = thread::spawn(move || {
            let deadline = Instant::now() + Duration::from_secs(60);
            while !watched.iter().all(|file| file.exists()) {
                assert!(Instant::now() < deadline, "{purpose:?}: git made no lock");
                thread::sleep(Duration::from_millis(5));
            }
            drop(tent_lives);
            Instant::now()
        });
        let stopped = Run {
            most: MOST_PASSED_ON,
            ..room.git(purpose, ["add", "kept"])
        };
        let ends = Ends {
            tent: Some(tent.as_fd()),
            ..Ends::default()
        };
        let done = room.run(&stopped, &ends).unwrap();
        let asked = ending.join().unwrap();

        assert!(asked.elapsed() >= Duration::from_secs(2), "{done:?}");
        assert_eq!(done.code, 137, "{purpose:?}: {done:?}");
        assert!(!lock.exists(), "{purpose:?}");
        // The first room keeps git from making this file.
        let _ = fs::remove_file(&ready);
        drop(room);
        for folder in ["commands", "rooms"] {
            assert_eq!(left_in_camp(&project, folder), Vec::<PathBuf>::new());
        }
        assert_eq!(*reports.lock().unwrap(), Vec::<String>::new());
    }
}

#[test]
fn keeps_a_git_that_attacks_in_the_rooms_where_it_changes_files() {
    let project = repository_beside_a_camp("doorman-attacked");
    let around = &project.around;
    write(&project.folder.join("closed"), "secret\n");
    write(&project.folder.join("held/file"), "held\n");
    write(&around.join("beside/file"), "beside\n");
    write(&project.folder.join(".git/shut"), "secret\n");
    fs::create_dir_all(project.folder.join(".git/hooks")).unwrap();
    symlink(".git", project.folder.join("link")).unwrap();
    fs::create_dir(around.join("tools")).unwrap();
    let script = around.join("tools/git");
    // The room lets the script start no process, so it uses only what the shell does itself.
    // A redirect that fails ends no shell, since none of these builtins is a special one.
    // An agent can lead git to any path that it knows, so the script uses those and not the one that git is given.
    install_script(
        &script,
        "#!/bin/sh\n\
         for file in \"$GIT_WORK_TREE/closed\" \"$GIT_DIR/shut\"\n\
         do line=; read -r line < \"$file\"; echo \"$line\"; done\n\
         for file in .git/config link/config .git/hooks/new link/hooks/new closed held/file ../beside/file kept\n\
         do true > \"$GIT_WORK_TREE/$file\"; done\n\
         true > \"$GIT_DIR/written\"; echo \"$GIT_DIR\" >&2\n",
    );
    let read = |name: &str| fs::read_to_string(around.join(name)).ok();
    let locked = [
        "project/.git/config",
        "project/.git/hooks/new",
        "project/closed",
        "project/held/file",
        "beside/file",
    ];
    let before = locked.map(read);

    let places = [
        ("tools", "read"),
        ("project/closed", "closed-file"),
        ("project/.git/shut", "closed-file"),
        ("project/held", "locked"),
        ("beside", "write"),
    ];
    let bwrap = Path::new("/usr/bin/bwrap");
    // Each room has whether git can write in the git folder by the path that it is given.
    for (purpose, writes_there) in [
        (Purpose::TheCommandOnFiles, false),
        (Purpose::TheCommandOnBoth, true),
    ] {
        write(&project.folder.join("kept"), "kept\n");
        let reports = Reports::default();
        let mut room = rooms(&project, &places, &script, bwrap, &reports).unwrap();
        let attack = Run {
            most: MOST_PASSED_ON,
            ..room.git(purpose, [] as [&str; 0])
        };
        let done = room.run(&attack, &Ends::default()).unwrap();
        let errors = String::from_utf8_lossy(&done.errors).into_owned();
        assert!(!String::from_utf8_lossy(&done.output).contains("secret"));
        assert_eq!(locked.map(read), before, "{purpose:?}");
        assert_eq!(read("project/kept"), Some(String::new()), "{purpose:?}");
        let written = project.folder.join(".git/written");
        assert_eq!(written.exists(), writes_there, "{purpose:?}: {errors}");
        // Where the folder really lies is told, and never the path that no agent may know.
        let told = project.folder.join(".git");
        assert!(
            errors.ends_with(&format!("{}\n", told.display())),
            "{errors}"
        );
        assert!(!errors.contains("/run/tenter"), "{errors}");
        assert_eq!(*reports.lock().unwrap(), Vec::<String>::new());
    }

    // The same attack succeeds where no room holds it.
    let outside = Command::new(&script)
        .env_clear()
        .env("GIT_DIR", project.folder.join(".git"))
        .env("GIT_WORK_TREE", &project.folder)
        .output()
        .unwrap();
    assert_eq!(String::from_utf8_lossy(&outside.stdout), "secret\nsecret\n");
    assert_eq!(locked.map(read), locked.map(|_| Some(String::new())));
}

#[test]
fn tells_why_a_room_was_not_made() {
    if let Some(sockets) = env::var_os(PART) {
        let made = call_for_commit(&env::current_dir().unwrap(), Path::new(&sockets));
        assert!(matches!(made, Ok(128)));
        return;
    }
    let project = repository_beside_a_camp("doorman-no-room");
    let (git_path, real_bwrap) = (Path::new("/usr/bin/git"), Path::new("/usr/bin/bwrap"));
    let mut room = rooms(&project, &[], git_path, real_bwrap, &Reports::default()).unwrap();
    room.open_questions(None).unwrap();
    let question = in_room(&project, &["ls-files"]);
    room.run(&question, &Ends::default()).unwrap();
    let folder = left_in_camp(&project, "rooms").remove(0);
    let first = fs::read_to_string(folder.join("first-process")).unwrap();
    let first: Value = serde_json::from_str(&first).unwrap();
    let process = i32::try_from(first["first_process"].as_i64().unwrap()).unwrap();
    kill_process(Pid::from_raw(process).unwrap(), Signal::KILL).unwrap();
    let deadline = Instant::now() + Duration::from_secs(60);
    while !folder.join("outcome").exists() {
        assert!(Instant::now() < deadline, "the killed room did not end");
        thread::sleep(Duration::from_millis(5));
    }
    let got = room.run(&question, &Ends::default()).unwrap_err();
    assert_eq!(
        String::from_utf8(got).unwrap(),
        "the git doorman got no answer from git: the room ended before git was started: \
         Broken pipe (os error 32): the command was not carried out, so run the command again"
    );
    drop(room);

    let tries = project.around.join("tries");
    let script = format!(
        "echo try >> '{}'; echo no room here >&2; exit 1",
        tries.display()
    );
    project.stand_in_for_bwrap("bwrap", &script);
    let reports = Reports::default();
    let bwrap = project.around.join("bwrap");
    let mut room = rooms(&project, &[], Path::new("/usr/bin/git"), &bwrap, &reports).unwrap();
    room.open_questions(None).unwrap();
    for changes in [Changes::Nothing, Changes::GitFolder] {
        let run = Run {
            changes,
            ..in_room(&project, &["ls-files"])
        };
        let got = room.run(&run, &Ends::default());
        let got = String::from_utf8(got.unwrap_err()).unwrap();
        assert_eq!(
            got,
            "the git doorman could not run git: bwrap could not make the tent: no room here: \
             something may have changed a file while the git room was made, so run the command again",
            "{changes:?}"
        );
        assert_eq!(fs::read_to_string(&tries).unwrap(), "try\ntry\n");
        fs::remove_file(&tries).unwrap();
    }
    drop(room);

    let mut daemon = Daemon::start(&project, &variables(&project));
    let tent = add_tent(&project, "one", Path::new("/usr/bin/git"), &[]);
    daemon.serve("one");
    let refuses_with = |want: &str| {
        // A call writes to the errors of its process, so this test makes it in a process of its own.
        let called = Command::new(env::current_exe().unwrap())
            .args(["--exact", "tells_why_a_room_was_not_made"])
            .env(PART, tent.folder.join("sockets"))
            .current_dir(&project.folder)
            .output()
            .unwrap();
        assert!(called.status.success(), "{called:?}");
        let want = format!("tenter: error: the git doorman could not run git: {want}\n");
        assert_eq!(String::from_utf8_lossy(&called.stderr), want);
    };
    let program = project.around.join("programs/tenter");
    fs::remove_file(&program).unwrap();
    refuses_with(&format!(
        "tenter makes the git rooms with {}, and there is no such file: \
         someone outside the tent must install it from the same version as tenter",
        program.display()
    ));
    // This is how a program of another version refuses the list.
    let other_version =
        "#!/bin/sh\necho 'tenter: error: the list has version 2 and not 3' >&2\nexit 125\n";
    install_script(&program, other_version);
    refuses_with(
        "tenter was replaced since the camp was started: someone outside the tent must run tenter up",
    );
}

#[test]
fn refuses_a_closed_place_that_has_become_a_link() {
    let project = repository_beside_a_camp("doorman-closed-link");
    symlink(
        project.around.join("elsewhere"),
        project.around.join("shut"),
    )
    .unwrap();
    let (git_path, bwrap) = (Path::new("/usr/bin/git"), Path::new("/usr/bin/bwrap"));
    let places = [("shut", "closed-folder")];
    let got = rooms(&project, &places, git_path, bwrap, &Reports::default());
    let got = got.err().unwrap();
    assert!(
        got.contains("shut was closed when this tent started"),
        "{got}"
    );
}

#[test]
fn refuses_a_maker_that_an_agent_could_replace() {
    let project = Project::new("doorman-maker");
    let base = &project.around;
    let program = Path::new(TENTER).canonicalize().unwrap();
    fs::create_dir(base.join("links")).unwrap();
    let link = base.join("links/tent");
    symlink(&program, &link).unwrap();
    let cases = [
        ("no widest list", &program, None, "did not note whether"),
        (
            "the file is open",
            &program,
            program.parent(),
            "for writing, and an agent could then replace",
        ),
        (
            "a link to it is open",
            &link,
            link.parent(),
            "for writing, and an agent could then replace",
        ),
    ];
    for (name, given, opened, want) in cases {
        let mut list = right_list()["finished"].take();
        list["widest"] = opened
            .map(|folder| place(folder.as_os_str().as_bytes(), "write"))
            .into_iter()
            .collect();
        let got = Maker::for_tent(given, list.to_string().as_bytes(), base);
        let got = String::from_utf8(got.err().unwrap()).unwrap();
        assert!(got.contains(want), "{name}: {got}");
        assert!(got.contains(given.to_str().unwrap()), "{name}: {got}");
    }
}

/// A folder outside every repository, which is gone when this is dropped.
struct Outside(PathBuf);

impl Outside {
    /// Makes the folder. No two tests may give the same name.
    fn new(name: &str) -> Self {
        let folder = env::temp_dir().join(format!("tenter-{name}-{}", std::process::id()));
        fs::create_dir(&folder).unwrap();
        Self(folder.canonicalize().unwrap())
    }
}

impl Drop for Outside {
    fn drop(&mut self) {
        // What is left when this fails lies in the system's temporary folder.
        let _ = fs::remove_dir_all(&self.0);
    }
}

/// Writes the content to the file, and makes the folders it lies in.
fn write(path: &Path, content: &str) {
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, content).unwrap();
}

/// Returns a reader of the settings of the user whose home folder is given, with these variables.
fn reader<'a>(home: &'a Path, variables: &'a [(Vec<u8>, Vec<u8>)]) -> Reader<'a> {
    Reader {
        git: Path::new("/usr/bin/git"),
        home,
        variables,
        limit: Duration::from_secs(60),
    }
}

/// Returns the one variable with the name and value.
fn variable(name: &str, value: &str) -> Vec<(Vec<u8>, Vec<u8>)> {
    vec![(name.as_bytes().to_vec(), value.as_bytes().to_vec())]
}

fn settings(pairs: &[(&str, &str)]) -> BTreeMap<Vec<u8>, Vec<u8>> {
    pairs
        .iter()
        .map(|(name, value)| (name.as_bytes().to_vec(), value.as_bytes().to_vec()))
        .collect()
}

#[test]
fn reads_your_settings_as_git_would() {
    let outside = Outside::new("doorman-yours");
    let base = &outside.0;
    let home = base.join("home");
    write(
        &home.join(".config/git/config"),
        "[user]\n\tname = second\n\temail = second@example.com\n[author]\n\tname = Writer\n",
    );
    let included = format!(
        "[user]\n\tname = first\n[committer]\n\tname =\n[core]\n\tpager = less\n\
         [filter \"yours\"]\n\tclean = cat\n[includeIf \"gitdir:{}/work/\"]\n\tpath = work\n",
        base.display()
    );
    write(&home.join(".gitconfig"), &included);
    write(
        &home.join("work"),
        "[user]\n\temail = work@example.com\n[core]\n\texcludesFile = ~/at-work\n\
         [filter \"at.work\"]\n\tsmudge = cat\n",
    );
    let machine = base.join("machine");
    write(&machine, "[filter \"machine\"]\n\tprocess = cat\n");
    write(
        &base.join("plain/other"),
        "[user]\n\tname = \"a \\\"b\\\" \\\\ c\"\n[core]\n\texcludesFile = ignored\n",
    );
    fs::create_dir(base.join("work")).unwrap();
    git(base, &["init", "-q", "work/shop"]);
    let shop = base.join("work/shop");
    git(&shop, &["config", "user.name", "of the repository"]);
    git(&shop, &["config", "filter.own.clean", "cat"]);
    git(&shop, &["commit", "-q", "--allow-empty", "-m", "first"]);
    git(&shop, &["worktree", "add", "-q", "../tree"]);
    fs::create_dir(shop.join("deep")).unwrap();

    let at_work = settings(&[
        ("user.name", "first"),
        ("user.email", "work@example.com"),
        ("author.name", "Writer"),
    ]);
    let elsewhere = settings(&[
        ("user.name", "first"),
        ("user.email", "second@example.com"),
        ("author.name", "Writer"),
    ]);
    // The name, the folder, the value of `GIT_CONFIG_GLOBAL`, the settings and the ignore file.
    let cases = [
        (
            "no repository",
            "plain",
            None,
            &elsewhere,
            "home/.config/git/ignore",
        ),
        (
            "below the top",
            "work/shop/deep",
            None,
            &at_work,
            "home/at-work",
        ),
        ("worktree", "work/tree", None, &at_work, "home/at-work"),
        (
            "another file",
            "plain",
            Some("other"),
            &settings(&[("user.name", "a \"b\" \\ c")]),
            "plain/ignored",
        ),
        (
            "missing file",
            "plain",
            Some("missing"),
            &settings(&[]),
            "home/.config/git/ignore",
        ),
    ];
    for (name, folder, global, want, ignore) in cases {
        let variables = global.map_or_else(Vec::new, |file| variable("GIT_CONFIG_GLOBAL", file));
        let yours = reader(&home, &variables);
        let folder = base.join(folder);
        let got = yours.read(&folder).unwrap();
        let copy = base.join("copy");
        fs::write(&copy, got.as_file()).unwrap();
        let from_copy = variable("GIT_CONFIG_GLOBAL", copy.to_str().unwrap());
        let read_back = reader(&home, &from_copy).read(&folder).unwrap();
        assert_eq!(&read_back.settings, want, "{name}");
        assert_eq!((&got.settings, got.unread), (want, None), "{name}");
        assert_eq!(
            yours.ignore_file(&folder).unwrap(),
            Some(base.join(ignore)),
            "{name}"
        );
    }

    let of_machine = variable("GIT_CONFIG_SYSTEM", machine.to_str().unwrap());
    let filters = reader(&home, &of_machine)
        .filters(&shop.join("deep"))
        .unwrap();
    let want = ["at.work", "machine", "yours"].map(|name| name.as_bytes().to_vec());
    assert_eq!(filters, want.into());

    // What such a line includes is not read, so no list of the filters is complete.
    let by_config = "[includeIf \"hasconfig:remote.*.url:x/**\"]\n\tpath = work\n";
    write(&home.join(".gitconfig"), &format!("{included}{by_config}"));
    assert!(reader(&home, &of_machine).filters(&shop).is_err());

    let shut = home.join(".config/git/config");
    fs::set_permissions(&shut, Permissions::from_mode(0o0)).unwrap();
    let got = reader(&home, &[]).read(&base.join("plain")).unwrap();
    assert_eq!(got.settings, settings(&[("user.name", "first")]));
    let unread = String::from_utf8(got.unread.unwrap()).unwrap();
    assert!(unread.starts_with(shut.to_str().unwrap()), "{unread}");
}

#[test]
fn no_git_folder_holds_the_reading_of_your_settings_up() {
    let outside = Outside::new("doorman-pipes");
    let base = &outside.0;
    let home = base.join("home");
    write(
        &home.join(".gitconfig"),
        "[user]\n\tname = me\n[includeIf \"onbranch:x\"]\n\tpath = none\n",
    );
    let cases = [
        ("HEAD", Ok(())),
        ("config", Err("must be an ordinary file")),
        ("commondir", Ok(())),
        ("config.worktree", Err("must be an ordinary file")),
        ("packed-refs", Err("must be an ordinary file")),
        ("included", Err("after 200ms")),
    ];
    for (name, want) in cases {
        git(base, &["init", "-q", name]);
        let pipe = base.join(name).join(".git").join(name);
        // Most of these files are not there in a new repository.
        let _ = fs::remove_file(&pipe);
        let made = Command::new("mkfifo").arg(&pipe).status().unwrap();
        assert!(made.success(), "{name}");
        let mut yours = reader(&home, &[]);
        if name == "included" {
            write(
                &base.join(name).join(".git/config"),
                "[include]\n\tpath = included\n",
            );
            yours.limit = Duration::from_millis(200);
        }
        // Without `HEAD` or with a `commondir`, the folder is no repository, and git never looks at it.
        let got = yours.read(&base.join(name));
        match want {
            Ok(()) => assert_eq!(
                got.unwrap().settings,
                settings(&[("user.name", "me")]),
                "{name}"
            ),
            Err(want) => {
                let words = String::from_utf8(got.unwrap_err()).unwrap();
                assert!(words.contains(want), "{name}: {words}");
            }
        }
    }
}

#[test]
fn turns_off_what_would_start_a_program_and_takes_no_ignore_file_of_an_agent() {
    let project = repository_beside_a_camp("doorman-settings");
    for (name, value) in [
        ("filter.a=b.clean", "cat"),
        ("filter.a=b.required", "true"),
        ("hook.named.command", "true"),
        ("hook.named.event", "pre-commit"),
        ("core.fsmonitor", "/no-such-monitor"),
        ("merge.autoStash", "true"),
        ("submodule.recurse", "true"),
        ("gc.auto", "1"),
        ("maintenance.auto", "true"),
    ] {
        git(&project.folder, &["config", name, value]);
    }
    let (git_path, bwrap) = (Path::new("/usr/bin/git"), Path::new("/usr/bin/bwrap"));
    let mut room = rooms(&project, &[], git_path, bwrap, &Reports::default()).unwrap();
    room.open_questions(None).unwrap();
    room.take_settings(&Ends::default()).unwrap();
    for (name, want) in [
        ("filter.a=b.clean", "\n"),
        ("filter.a=b.required", "false\n"),
        ("hook.named.enabled", "false\n"),
        ("core.fsmonitor", "false\n"),
        ("merge.autoStash", "false\n"),
        ("submodule.recurse", "false\n"),
        ("gc.auto", "0\n"),
        ("maintenance.auto", "false\n"),
    ] {
        let question = room.git(Purpose::Question, ["config", "--get", name]);
        let done = room.ask(question, &[], &Ends::default()).unwrap();
        assert_eq!(String::from_utf8_lossy(&done.output), want, "{name}");
    }

    let home = project.around.join("home");
    let got = room.identity(&reader(&home, &[])).unwrap_err();
    let got = String::from_utf8(got).unwrap();
    assert!(
        got.starts_with("a commit or tag needs the setting user.name"),
        "{got}"
    );

    write(&project.around.join("kept-outside/git/ignore"), "*.log\n");
    fs::create_dir_all(project.folder.join("xdg/git")).unwrap();
    symlink(
        project.around.join("kept-outside/git/ignore"),
        project.folder.join("xdg/git/ignore"),
    )
    .unwrap();
    let read = |folder: PathBuf| {
        let variables = variable("XDG_CONFIG_HOME", folder.to_str().unwrap());
        room.read_ignore_file(&reader(&home, &variables))
            .map_err(|words| String::from_utf8(words).unwrap())
    };
    let kept = read(project.around.join("kept-outside"));
    assert_eq!(kept, Ok(Some(b"*.log\n".to_vec())));
    let got = read(project.folder.join("xdg")).unwrap_err();
    assert!(got.contains("which an agent can change"), "{got}");
}

#[test]
fn makes_no_attributes_behind_a_link() {
    let project = repository_beside_a_camp("doorman-attributes");
    let info = project.folder.join(".git/info");
    let elsewhere = project.around.join("elsewhere");
    fs::remove_dir_all(&info).unwrap();
    fs::create_dir(&elsewhere).unwrap();
    symlink(&elsewhere, &info).unwrap();
    let (git_path, bwrap) = (Path::new("/usr/bin/git"), Path::new("/usr/bin/bwrap"));
    let got = rooms(&project, &[], git_path, bwrap, &Reports::default());
    let got = got.err().unwrap();
    assert!(got.contains("info must be a folder"), "{got}");
    assert_eq!(fs::read_dir(&elsewhere).unwrap().count(), 0);
}

#[test]
fn covers_the_other_repositories_in_the_checkout() {
    let project = repository_beside_a_camp("doorman-covers");
    let folder = &project.folder;
    for name in ["sub", "new/deep", "mixed", "unfetched/deep"] {
        fs::create_dir_all(folder.join(name)).unwrap();
    }
    let unfetched = "160000,1234567890123456789012345678901234567890,unfetched";
    git(folder, &["update-index", "--add", "--cacheinfo", unfetched]);
    git(&folder.join("sub"), &["init", "-q"]);
    git(
        &folder.join("sub"),
        &["commit", "-q", "--allow-empty", "-m", "first"],
    );
    fs::write(folder.join("mixed/kept"), "kept\n").unwrap();
    git(folder, &["add", "sub", "mixed/kept"]);
    git(&folder.join("new"), &["init", "-q"]);
    git(&folder.join("mixed"), &["init", "-q"]);

    let (git_path, bwrap) = (Path::new("/usr/bin/git"), Path::new("/usr/bin/bwrap"));
    let cases = [
        ("", Ok(vec!["sub", "unfetched", "mixed/.git", "new"])),
        ("sub", Err("sub is another repository than")),
        ("new/deep", Err("new/deep lies in")),
        ("unfetched", Err("git submodule update --init")),
        ("unfetched/deep", Err("git submodule update --init")),
    ];
    for (asked, want) in cases {
        // Collecting the parts drops the slash that joining an empty name adds.
        let asked_in: PathBuf = folder.join(asked).components().collect();
        let reports = Reports::default();
        let mut room = rooms_in(&project, &asked_in, &[], &[], git_path, bwrap, &reports).unwrap();
        room.open_questions(None).unwrap();
        let got = room.take_covers(&Ends::default());
        match want {
            Ok(want) => {
                got.unwrap();
                let covered: Vec<&Path> = room
                    .covers
                    .iter()
                    .map(|cover| cover.path.as_path())
                    .collect();
                let want: Vec<PathBuf> = want.iter().map(|name| folder.join(name)).collect();
                assert_eq!(covered, want);
            }
            Err(want) => {
                let words = String::from_utf8(got.unwrap_err()).unwrap();
                assert!(words.contains(want), "{asked}: {words}");
            }
        }
    }
}

/// Returns what git writes when it is run in the folder with the arguments.
fn git_output(folder: &Path, arguments: &[&str]) -> Vec<u8> {
    let ended = Command::new("git")
        .args(arguments)
        .current_dir(folder)
        .env_clear()
        .env("PATH", env::var_os("PATH").unwrap_or_default())
        .env("HOME", folder)
        .env("GIT_CONFIG_NOSYSTEM", "1")
        .output()
        .expect("git can be started");
    ended.stdout
}

/// Makes a program that git would run as a hook.
fn make_hook(path: &Path) {
    write(path, "#!/bin/sh\n");
    fs::set_permissions(path, Permissions::from_mode(0o755)).unwrap();
}

/// One request to the doorman, and what must come of it.
struct Asked {
    name: &'static str,
    /// The files that are written before the request, and whether git adds them by itself.
    written: &'static [(&'static [u8], bool)],
    command: &'static str,
    options: &'static [&'static str],
    paths: &'static [&'static [u8]],
    code: u8,
    /// What the errors must hold.
    says: &'static str,
    /// The files of the commit that is made, when one is.
    committed: Option<&'static [&'static [u8]]>,
}

const ASKED: Asked = Asked {
    name: "",
    written: &[],
    command: "commit",
    options: &[],
    paths: &[],
    code: 0,
    says: "",
    committed: None,
};

#[test]
fn takes_of_an_add_and_a_commit_only_what_it_can() {
    let project = Project::new("doorman-commands");
    let folder = &project.folder;
    let around = &project.around;
    git(folder, &["init", "-q", "-b", "main"]);
    fs::create_dir(folder.join("other")).unwrap();
    git(&folder.join("other"), &["init", "-q"]);
    fs::write(folder.join("other/file"), "other\n").unwrap();
    fs::create_dir(around.join("camp")).unwrap();
    write(
        &around.join("home/.gitconfig"),
        "[user]\n\tname = me\n\temail = me@example.com\n",
    );

    let cases = [
        Asked {
            name: "a path before the first commit",
            written: &[(b"kept", true)],
            paths: &[b"kept"],
            committed: Some(&[b"kept"]),
            ..ASKED
        },
        Asked {
            name: "all beside another repository",
            written: &[(b"kept", false), (b"new.txt", false)],
            command: "add",
            options: &["--all"],
            says: "tenter: left out, in another repository: other\n",
            ..ASKED
        },
        Asked {
            name: "what was added",
            committed: Some(&[b"kept", b"new.txt"]),
            ..ASKED
        },
        Asked {
            name: "nothing but what is left out",
            paths: &[b"other/file"],
            code: 1,
            says: "tenter: left out, in another repository: other/file\n",
            ..ASKED
        },
        Asked {
            name: "--all",
            written: &[(b"kept", false)],
            options: &["--all"],
            committed: Some(&[b"kept"]),
            ..ASKED
        },
        Asked {
            name: "--include",
            written: &[(b"new.txt", true), (b"kept", false)],
            options: &["--include"],
            paths: &[b"kept"],
            committed: Some(&[b"kept", b"new.txt"]),
            ..ASKED
        },
        Asked {
            name: "--only",
            written: &[(b"new.txt", true), (b"kept", false)],
            options: &["--only"],
            paths: &[b"kept"],
            committed: Some(&[b"kept"]),
            ..ASKED
        },
        Asked {
            name: "a dry run",
            options: &["--dry-run", "--all"],
            ..ASKED
        },
        Asked {
            name: "a contradiction",
            options: &["--all"],
            paths: &[b"kept"],
            code: 128,
            says: "-a does not make sense",
            ..ASKED
        },
        Asked {
            name: "a wildcard",
            written: &[(b"a.md", false), (b"b.md", false)],
            command: "add",
            paths: &[b"*.md"],
            ..ASKED
        },
        Asked {
            name: "what the wildcard matched",
            committed: Some(&[b"a.md", b"b.md", b"new.txt"]),
            ..ASKED
        },
        Asked {
            name: "a path that excludes",
            written: &[(b"c.txt", false), (b"d.txt", false)],
            command: "add",
            paths: &[b".", b":!d.txt"],
            ..ASKED
        },
        Asked {
            name: "a name that is no UTF-8",
            written: &[(b"\xff.txt", false)],
            command: "add",
            paths: &[b"\xff.txt"],
            ..ASKED
        },
        Asked {
            name: "what was added beside it",
            committed: Some(&[b"c.txt", b"\xff.txt"]),
            ..ASKED
        },
        Asked {
            name: "a hook",
            written: &[(b"kept", false)],
            options: &["--all"],
            says: "tenter: git hooks were skipped: pre-commit\n",
            committed: Some(&[b"kept"]),
            ..ASKED
        },
        Asked {
            name: "a hook that the tent cannot read",
            written: &[(b"kept", false)],
            options: &["--all"],
            committed: Some(&[b"kept"]),
            ..ASKED
        },
    ];

    let places = [
        ("/usr", "read"),
        ("project", "write"),
        ("project/.git", "locked"),
    ];
    let mut list = finished(
        around,
        &places,
        &[("project", "project/.git", "project/.git")],
    );
    list["home"] = raw(around.join("home").as_os_str().as_bytes());
    list["widest"] = json!([place(folder.as_os_str().as_bytes(), "write")]);
    let list = list.to_string();
    let camp = around.join("camp");
    let head = || git_output(folder, &["rev-parse", "--quiet", "--verify", "HEAD"]);
    for (number, case) in cases.iter().enumerate() {
        let name = case.name;
        if name == "a hook" {
            make_hook(&folder.join(".git/hooks/pre-commit"));
        }
        if name == "a hook that the tent cannot read" {
            make_hook(&around.join("hidden/pre-commit"));
            let hidden = around.join("hidden");
            git(
                folder,
                &["config", "core.hooksPath", hidden.to_str().unwrap()],
            );
        }
        for &(file, is_added) in case.written {
            let path = folder.join(std::ffi::OsStr::from_bytes(file));
            fs::write(path, format!("{number}\n")).unwrap();
            if is_added {
                git(folder, &["add", std::str::from_utf8(file).unwrap()]);
            }
        }
        let message = (case.command == "commit" && !case.options.contains(&"--dry-run"))
            .then(|| raw("message"));
        let content = request(json!({
            "folder": raw(folder.as_os_str().as_bytes()),
            "command": case.command,
            "options": case.options,
            "message": message,
            "paths": case.paths.iter().map(|path| raw(*path)).collect::<Vec<_>>(),
        }));
        let taken =
            read_request(content.as_slice()).map_err(|words| String::from_utf8(words).unwrap());
        let tent = Tent {
            list: list.as_bytes(),
            others: &[],
            git: Path::new("/usr/bin/git"),
            bwrap: Path::new("/usr/bin/bwrap"),
            maker: Path::new(TENTER),
            camp_folder: &camp,
            variables: &[],
            settings_limit: Duration::from_secs(60),
            command_limit: Duration::from_secs(60),
            report: Arc::new(|words: &[u8]| panic!("{}", String::from_utf8_lossy(words))),
        };
        let before = head();
        let done = carry_out(&tent, &taken.unwrap(), &Ends::default())
            .map_err(|words| String::from_utf8_lossy(&words).into_owned())
            .unwrap_or_else(|words| panic!("{name}: {words}"));
        let errors = String::from_utf8_lossy(&done.errors);
        assert_eq!(done.code, case.code, "{name}: {errors}");
        assert!(errors.contains(case.says), "{name}: {errors}");
        let is_told = errors.contains("hooks were skipped");
        assert_eq!(is_told, case.says.contains("hooks"), "{name}: {errors}");
        let committed = (head() != before).then(|| {
            let shown = git_output(
                folder,
                &[
                    "show",
                    "--name-only",
                    "--format=",
                    "--no-renames",
                    "-z",
                    "HEAD",
                ],
            );
            shown
                .split(|&byte| byte == 0)
                .filter(|file| !file.is_empty())
                .map(<[u8]>::to_vec)
                .collect::<Vec<_>>()
        });
        let want = case
            .committed
            .map(|files| files.iter().map(|file| file.to_vec()).collect::<Vec<_>>());
        assert_eq!(committed, want, "{name}: {errors}");
    }
}

/// One command that reads a branch which another git can move meanwhile: it is carried out or refused.
struct Moving {
    name: &'static str,
    has_tables: bool,
    /// Whether the other git moves the branch already when the doorman reads your name.
    is_early: bool,
    /// A part of the words of the refusal, for a command that is refused.
    refusal: Option<&'static str>,
    /// The checkout that the command works in: `project`, or its worktree `tree`.
    checkout: &'static str,
    moved: &'static str,
    /// The command and what else the request holds.
    fields: Value,
    /// The branch that is checked out afterwards.
    branch: &'static str,
    /// What the file `kept` holds afterwards, when it is there.
    kept: Option<&'static str>,
    /// Whether the answer says that the branch was moved.
    is_told: bool,
}

/// Makes a repository with a worktree beside it. The branch `target` can be judged,
/// and the next commit, on `bad`, adds a link that leads out.
fn repository_with_a_bad_commit(name: &str, has_tables: bool) -> Project {
    let project = Project::new(name);
    let folder = &project.folder;
    let form: &[&str] = if has_tables {
        &["--ref-format=reftable"]
    } else {
        &[]
    };
    git(folder, &[&["init", "-q", "-b", "main"], form].concat());
    for (branch, content) in [
        ("main", "first\n"),
        ("target", "judged\n"),
        ("bad", "bad\n"),
    ] {
        if branch != "main" {
            git(folder, &["checkout", "-q", "-b", branch]);
        }
        write(&folder.join("kept"), content);
        if branch == "bad" {
            symlink("/etc/passwd", folder.join("evil")).unwrap();
        }
        git(folder, &["add", "--all"]);
        git(folder, &["commit", "-q", "-m", branch]);
    }
    git(folder, &["checkout", "-q", "main"]);
    git(folder, &["worktree", "add", "-q", "-b", "side", "../tree"]);
    fs::create_dir(project.around.join("camp")).unwrap();
    project
}

#[test]
fn a_branch_that_moves_after_the_judging_brings_no_other_files() {
    let usual = || Moving {
        name: "",
        has_tables: false,
        is_early: false,
        refusal: None,
        checkout: "project",
        moved: "target",
        fields: json!({"command": "switch", "source": raw("target")}),
        branch: "target",
        kept: Some("judged\n"),
        is_told: true,
    };
    let checkout = || json!({"command": "checkout", "source": raw("target")});
    let on_main = || Moving {
        moved: "main",
        branch: "main",
        kept: Some("first\n"),
        ..usual()
    };
    let refused_unborn = || Moving {
        moved: "unborn",
        branch: "unborn",
        kept: Some("first\n"),
        refusal: Some("has no commit yet"),
        is_told: false,
        ..usual()
    };
    let cases = [
        Moving {
            name: "switch",
            ..usual()
        },
        Moving {
            name: "checkout in a worktree",
            checkout: "tree",
            fields: checkout(),
            ..usual()
        },
        Moving {
            // The branches are locked meanwhile, so the other git cannot move one.
            name: "switch with tables",
            has_tables: true,
            is_told: false,
            ..usual()
        },
        Moving {
            name: "checkout with tables in a worktree",
            has_tables: true,
            checkout: "tree",
            fields: checkout(),
            ..usual()
        },
        Moving {
            name: "checkout of HEAD",
            fields: json!({"command": "checkout", "options": ["--force"], "source": raw("HEAD")}),
            ..on_main()
        },
        Moving {
            name: "checkout of a new branch",
            fields: json!({"command": "checkout", "options": ["--force"], "new_name": raw("new")}),
            branch: "new",
            is_told: false,
            ..on_main()
        },
        Moving {
            name: "restore from HEAD",
            fields: json!({
                "command": "restore", "options": ["--staged", "--worktree"], "paths": [raw(".")]
            }),
            is_told: false,
            ..on_main()
        },
        Moving {
            name: "reset before the first commit",
            moved: "unborn",
            fields: json!({"command": "reset", "options": ["--hard"]}),
            branch: "unborn",
            kept: None,
            is_told: false,
            ..usual()
        },
        Moving {
            name: "checkout of a new branch before the first commit",
            moved: "unborn",
            fields: json!({"command": "checkout", "options": ["--force"], "new_name": raw("new")}),
            branch: "new",
            kept: Some("first\n"),
            is_told: false,
            ..usual()
        },
        Moving {
            name: "detach before the first commit",
            fields: json!({"command": "switch", "options": ["--detach"]}),
            ..refused_unborn()
        },
        Moving {
            name: "restore before the first commit",
            fields: json!({
                "command": "restore", "options": ["--staged", "--worktree"], "paths": [raw(".")]
            }),
            ..refused_unborn()
        },
        Moving {
            // The lock of the branches is taken after your name is read.
            name: "switch with tables of a branch that is moved before they are locked",
            has_tables: true,
            is_early: true,
            refusal: Some("was moved while the command was judged"),
            branch: "main",
            kept: Some("first\n"),
            is_told: false,
            ..usual()
        },
    ];
    for (number, case) in cases.into_iter().enumerate() {
        let name = case.name;
        let project =
            repository_with_a_bad_commit(&format!("doorman-moving-{number}"), case.has_tables);
        let around = &project.around;
        let folder = around.join(case.checkout);
        if case.moved == "unborn" {
            git(&folder, &["checkout", "-q", "--orphan", "unborn"]);
        } else if case.moved == "main" {
            write(&folder.join("kept"), "changed\n");
        }
        // The first room is that for questions, and the doorman has judged once it makes the second.
        let moved = format!("refs/heads/{}", case.moved);
        let script = format!(
            "/usr/bin/mkdir '{}' 2>/dev/null || /usr/bin/git -C '{}' update-ref {moved} refs/heads/bad \
             </dev/null >/dev/null 2>&1\n\
             exec /usr/bin/bwrap \"$@\"",
            around.join("asked").display(),
            project.folder.display()
        );
        project.stand_in_for_bwrap("bwrap", &script);

        let mut places = vec![
            ("/usr", "read"),
            ("project", "write"),
            ("project/.git", "locked"),
            ("tree", "write"),
            ("tree/.git", "locked"),
        ];
        let repositories = [
            ("project", "project/.git", "project/.git"),
            ("tree", "project/.git/worktrees/tree", "project/.git"),
        ];
        let mut git_program = PathBuf::from("/usr/bin/git");
        if case.is_early {
            // The git that reads your name runs outside the rooms, and only when you have settings. Unlike a git
            // in a room, it is given the file.
            fs::create_dir(around.join("home")).unwrap();
            write(&around.join("home/.gitconfig"), "[user]\n\tname = You\n");
            fs::create_dir(around.join("tools")).unwrap();
            git_program = around.join("tools/git");
            let script = format!(
                "#!/bin/sh\n\
                 case \"$*\" in *--file*'(user|author|committer)'*)\n\
                 /usr/bin/git -C '{}' update-ref {moved} refs/heads/bad </dev/null >/dev/null 2>&1 ;;\n\
                 esac\n\
                 exec /usr/bin/git \"$@\"\n",
                project.folder.display()
            );
            install_script(&git_program, &script);
            places.push(("tools", "read"));
        }
        let mut list = finished(around, &places, &repositories);
        list["home"] = raw(around.join("home").as_os_str().as_bytes());
        list["widest"] = json!([place(around.as_os_str().as_bytes(), "read")]);
        list["git_commands"] = ["switch", "checkout", "restore", "reset"].map(raw).into();
        let list = list.to_string();
        let camp = around.join("camp");
        let tent = Tent {
            list: list.as_bytes(),
            others: &[],
            git: &git_program,
            bwrap: &around.join("bwrap"),
            maker: Path::new(TENTER),
            camp_folder: &camp,
            variables: &[],
            settings_limit: Duration::from_secs(60),
            command_limit: Duration::from_secs(60),
            report: Arc::new(|words: &[u8]| panic!("{}", String::from_utf8_lossy(words))),
        };
        let mut fields = case.fields;
        fields["folder"] = raw(folder.as_os_str().as_bytes());
        let taken = read_request(request(fields).as_slice())
            .map_err(|words| String::from_utf8(words).unwrap())
            .unwrap();
        let done = carry_out(&tent, &taken, &Ends::default())
            .map(|done| (done.code, done.errors))
            .map_err(|words| String::from_utf8_lossy(&words).into_owned());
        let errors = match (done, case.refusal) {
            (Ok((code, errors)), None) => {
                let errors = String::from_utf8_lossy(&errors).into_owned();
                assert_eq!(code, 0, "{name}: {errors}");
                errors
            }
            (Err(words), Some(refusal)) => {
                assert!(words.contains(refusal), "{name}: {words}");
                words
            }
            (Ok((code, _)), Some(_)) => panic!("{name}: ended with {code} and no refusal"),
            (Err(words), None) => panic!("{name}: {words}"),
        };
        let evil = folder.join("evil");
        assert!(!evil.is_symlink(), "{name}: {errors}");
        let kept = fs::read_to_string(folder.join("kept")).ok();
        assert_eq!(kept.as_deref(), case.kept, "{name}: {errors}");
        let branch = git_output(&folder, &["symbolic-ref", "HEAD"]);
        let branch = String::from_utf8_lossy(&branch);
        assert_eq!(branch, format!("refs/heads/{}\n", case.branch), "{name}");
        let is_told = errors.contains("was moved while git worked");
        assert_eq!(is_told, case.is_told, "{name}: {errors}");
        // A refused command starts no second room, so nothing says where the branch is.
        if case.refusal.is_none() {
            let ids = git_output(&folder, &["rev-parse", &moved, "refs/heads/bad"]);
            let ids = String::from_utf8_lossy(&ids);
            let (now, bad) = ids.trim().split_once('\n').unwrap();
            let is_locked = case.has_tables && case.checkout == "project";
            assert_eq!(now == bad, !is_locked, "{name}: where the branch is");
        }
        let lock = project.folder.join(".git/reftable/tables.list.lock");
        assert!(!lock.exists(), "{name}");

        // A git that reads the moved branch by its name makes the link.
        git(&folder, &["update-ref", &moved, "refs/heads/bad"]);
        git(&folder, &["checkout", "-q", "--force", case.moved]);
        assert!(evil.is_symlink(), "{name}");
    }
}

/// Makes a live tent that can write in the project, with these places beside, and with the git given outside it.
fn add_tent(project: &Project, name: &str, git: &Path, places: &[(&str, &str)]) -> LiveTent {
    let own = [
        ("/usr", "read"),
        ("project", "write"),
        ("project/.git", "locked"),
    ];
    let places: Vec<(&str, &str)> = own.iter().chain(places).copied().collect();
    let repositories = [("project", "project/.git", "project/.git")];
    let mut list = finished(&project.around, &places, &repositories);
    list["home"] = raw(project.around.join("home").as_os_str().as_bytes());
    list["widest"] = json!([place(project.folder.as_os_str().as_bytes(), "write")]);
    list["programs"] = json!([{"name": raw("git"), "path": raw("/usr/bin/git")}]);
    LiveTent::new(project, name, &list, git)
}

/// Returns the variables for the daemon of a user who has a name in the settings of git.
fn variables(project: &Project) -> Value {
    write(
        &project.around.join("home/.gitconfig"),
        "[user]\n\tname = me\n\temail = me@example.com\n",
    );
    let home = [b"HOME=", project.around.join("home").as_os_str().as_bytes()].concat();
    json!({"environment": [raw(home)]})
}

/// Connects to the socket of the doorman in the tent.
fn connect_to_doorman(tent: &LiveTent) -> io::Result<UnixStream> {
    connect(&tent.folder.join("sockets"), "door")
}

/// Calls the doorman through its socket in the folder for a commit in the repository, and returns what comes of it.
fn call_for_commit(repository: &Path, sockets: &Path) -> Result<u8, Failed> {
    let folder = raw(repository.as_os_str().as_bytes());
    let content = request(json!({
        "folder": folder,
        "command": "commit",
        "options": ["--allow-empty"],
        "message": raw("message"),
    }));
    let call = Call::new(
        from_value(json!([raw(content)])).unwrap(),
        from_value(folder).unwrap(),
    );
    // The path of a socket has a short limit, which the folder of the build can pass.
    let sockets = File::open(sockets).unwrap();
    let socket = format!("/proc/self/fd/{}/door", sockets.as_raw_fd());
    call.make(Path::new(&socket), Input::Nothing)
}

/// Has the tent make a commit, and checks that it is made.
fn commit_through(project: &Project, tent: &LiveTent) {
    let made = call_for_commit(&project.folder, &tent.folder.join("sockets"));
    assert!(matches!(made, Ok(0)));
}

#[test]
fn serves_the_live_tents_of_the_daemon_and_no_other() {
    let project = repository_beside_a_camp("doorman-serves");
    let git_path = Path::new("/usr/bin/git");
    let mut daemon = Daemon::start(&project, &variables(&project));
    let [one, two] = ["one", "two"].map(|name| {
        let tent = add_tent(&project, name, git_path, &[]);
        daemon.serve(name);
        tent
    });
    let gone = add_tent(&project, "gone", git_path, &[]);
    fs::remove_dir(gone.folder.join("sockets")).unwrap();
    let answer = answer_on(ask_to_serve(&project, 6, "gone")).unwrap();
    assert_eq!(answer["serves"], false, "{answer}");

    commit_through(&project, &one);
    commit_through(&project, &two);
    thread::scope(|scope| {
        scope.spawn(|| commit_through(&project, &one));
        scope.spawn(|| commit_through(&project, &two));
    });

    // A connection takes its place before its request has come, for which it gets ten seconds.
    let fill = |tent, count| -> Vec<UnixStream> {
        let silent = (0..count).map(|_| connect_to_doorman(tent).unwrap());
        silent.collect()
    };
    let full = fill(&one, 16);
    let refused = call_for_commit(&project.folder, &one.folder.join("sockets"));
    assert!(
        matches!(&refused, Err(Failed::Refused(reason)) if reason.starts_with("16 commands of this tent")),
        "a tent has more than 16 commands at once"
    );
    let almost_full = fill(&two, 15);
    commit_through(&project, &two);
    drop((full, almost_full));

    let sockets = one.folder.join("sockets");
    drop(one);
    let deadline = Instant::now() + Duration::from_secs(60);
    while connect(&sockets, "door").is_ok() {
        assert!(Instant::now() < deadline, "the ended tent is answered");
        thread::sleep(Duration::from_millis(5));
    }
    commit_through(&project, &two);
    let count = git_output(&project.folder, &["rev-list", "--count", "HEAD"]);
    assert_eq!(String::from_utf8_lossy(&count), "7\n");

    daemon.ask_to_end(Signal::TERM);
    daemon.close_proxy();
    assert!(daemon.wait().success());
}

/// Returns the numbers of the processes that have the file open.
fn holders(file: &Path) -> Vec<u32> {
    // A process in a room can name the file by another path, so the file itself is compared.
    let identity = |file: fs::Metadata| (file.dev(), file.ino());
    let wanted = identity(fs::metadata(file).unwrap());
    let processes = fs::read_dir("/proc").unwrap();
    processes
        .filter_map(|process| {
            let number: u32 = process.ok()?.file_name().to_str()?.parse().ok()?;
            // The files of another user's process, and of one that has ended, cannot be listed.
            let files = fs::read_dir(format!("/proc/{number}/fd")).ok()?;
            files
                .filter_map(|open| fs::metadata(open.ok()?.path()).ok())
                .any(|open| identity(open) == wanted)
                .then_some(number)
        })
        .collect()
}

#[test]
fn stops_git_and_clears_up_when_the_daemon_is_asked_to_end() {
    let project = repository_beside_a_camp("doorman-ends");
    let script = project.around.join("tools/git");
    // The room lets the script start no process, so it waits in the shell itself.
    write(
        &script,
        "#!/bin/sh\ncase \"$1\" in commit) trap '' TERM; : > \"$GIT_DIR/index.lock\"; while :; do :; done;; esac\n\
         exec /usr/bin/git \"$@\"\n",
    );
    fs::set_permissions(&script, Permissions::from_mode(0o755)).unwrap();
    let mut daemon = Daemon::start(&project, &variables(&project));
    let tent = add_tent(&project, "one", &script, &[("tools", "read")]);
    daemon.serve("one");

    let (repository, sockets) = (project.folder.clone(), tent.folder.join("sockets"));
    let asker = thread::spawn(move || call_for_commit(&repository, &sockets));
    let lock = project.folder.join(".git/index.lock");
    let deadline = Instant::now() + Duration::from_secs(60);
    while !lock.exists() {
        assert!(Instant::now() < deadline, "git made no lock");
        thread::sleep(Duration::from_millis(5));
    }
    let _silent = connect_to_doorman(&tent).unwrap();
    // The daemon turns off core dumps, which also keeps its open files from being listed. So the lock is taken,
    // and of the processes that can be listed only the proxy has its file open, and not git.
    let lock_file = project.around.join("camp/program.lock");
    let taken = File::open(&lock_file).unwrap().try_lock();
    assert!(matches!(taken, Err(TryLockError::WouldBlock)), "{taken:?}");
    let proxy = fs::read_to_string(project.around.join("camp/proxy-process")).unwrap();
    let proxy: u32 = proxy.lines().next().unwrap().parse().unwrap();
    assert_eq!(holders(&lock_file), [proxy]);

    daemon.ask_to_end(Signal::TERM);
    daemon.close_proxy();
    let asked = Instant::now();
    assert!(daemon.wait().success());
    // A request has ten seconds to come, and the silent connection is not waited for.
    assert!(asked.elapsed() < Duration::from_secs(9));
    // The doorman says nothing of a command that it stopped so, since it does not know what git got done.
    assert!(matches!(asker.join().unwrap(), Err(Failed::Lost)));
    assert!(!lock.exists());
    for folder in ["commands", "rooms"] {
        assert_eq!(left_in_camp(&project, folder), Vec::<PathBuf>::new());
    }
}

struct Case {
    name: &'static str,
    /// The form of the note of the command.
    version: i64,
    /// Whether a note of an unknown form lies beside it.
    has_unknown: bool,
    /// When the command began, in seconds from now.
    began: i64,
    /// When the command is over at the latest, in seconds from now.
    latest: i64,
    /// What `HEAD` names.
    head: &'static str,
    /// A link with the name of a lock, which leads to `git/target`.
    link: Option<&'static str>,
    /// The files that are there, and whether each stays.
    files: &'static [(&'static str, bool)],
}

const USUAL: Case = Case {
    name: "",
    version: 2,
    has_unknown: false,
    began: -60,
    latest: 7200,
    head: "ref: refs/heads/topic\n",
    link: None,
    files: &[("git/index.lock", false)],
};

/// Writes the note of a command in the camp's folder, with a process that stands for the first one of its room.
fn note_command(around: &Path, case: &Case) -> Child {
    let child = Command::new("sleep").arg("100").spawn().unwrap();
    let number = child.id();
    let started = start_time(Pid::from_child(&child)).unwrap();
    let now = SystemTime::now().duration_since(UNIX_EPOCH).unwrap();
    let now = i64::try_from(now.as_secs()).unwrap();
    let path = |name: &str| raw(around.join(name).as_os_str().as_bytes());
    let new_names = ["refs/heads/made", "refs/tags/v1", "refs/heads/../../out"].map(raw);
    let mut note = json!({
        "version": case.version,
        "git_folder": path("git"),
        "common_folder": path("common"),
        "began": (now + case.began) * 1_000_000_000,
        "latest": (now + case.latest) * 1_000_000_000,
        "new_names": new_names,
        "new": 1,
    });
    let first = json!({"first_process": number, "first_process_start": started});
    if case.version == 1 {
        note["first_process"] = first["first_process"].clone();
        note["first_process_start"] = first["first_process_start"].clone();
    } else {
        let room = around.join("camp/rooms/one");
        fs::create_dir_all(&room).unwrap();
        fs::write(room.join("lock"), "").unwrap();
        fs::write(room.join("first-process"), first.to_string()).unwrap();
        note["room_folder"] = path("camp/rooms/one");
    }
    let notes = around.join("camp/commands");
    fs::create_dir_all(&notes).unwrap();
    fs::write(notes.join("one"), note.to_string()).unwrap();
    fs::write(notes.join("half.new"), "{").unwrap();
    if case.has_unknown {
        fs::write(notes.join("unknown"), r#"{"version": 3}"#).unwrap();
    }
    child
}

#[test]
fn clears_up_after_a_killed_doorman_and_nothing_else() {
    let cases = [
        Case {
            name: "every lock",
            files: &[
                ("git/index.lock", false),
                ("git/HEAD.lock", false),
                ("git/next-index-12.lock", false),
                ("git/AUTO_MERGE.lock", false),
                ("git/CHERRY_PICK_HEAD.lock", false),
                ("git/REVERT_HEAD.lock", false),
                ("git/ORIG_HEAD.lock", false),
                ("git/MERGE_MSG.lock", false),
                ("git/reftable/tables.list.lock", false),
                ("common/packed-refs.lock", false),
                ("common/reftable/0x01.ref.lock", false),
                ("common/refs/heads/topic.lock", false),
                ("common/refs/heads/made.lock", false),
                ("common/refs/tags/v1.lock", false),
                ("common/refs/heads/other.lock", true),
                ("common/out.lock", true),
                ("git/other.lock", true),
                ("git/next-index.lock", true),
                ("common/index.lock", true),
            ],
            ..USUAL
        },
        Case {
            name: "a note of the form of v1.0.0",
            version: 1,
            ..USUAL
        },
        Case {
            name: "a note of another form beside a good one",
            has_unknown: true,
            ..USUAL
        },
        Case {
            name: "a lock from before the command began",
            began: 3600,
            files: &[
                ("git/index.lock", true),
                ("common/refs/heads/topic.lock", true),
            ],
            ..USUAL
        },
        Case {
            name: "a lock from after the command was over",
            latest: -30,
            files: &[
                ("git/index.lock", true),
                ("common/refs/heads/topic.lock", true),
            ],
            ..USUAL
        },
        Case {
            name: "a link with the name of a lock",
            link: Some("git/index.lock"),
            files: &[("git/target", true)],
            ..USUAL
        },
        Case {
            name: "a branch name that leads out",
            head: "ref: refs/heads/../../topic\n",
            files: &[("common/topic.lock", true)],
            ..USUAL
        },
    ];
    let left = b"another version of tenter noted a git command: \
        look for lock files that it left in your repositories";
    let project = Project::new("doorman");
    for (number, case) in cases.iter().enumerate() {
        let name = case.name;
        let around = project.around.join(number.to_string());
        fs::create_dir_all(around.join("git")).unwrap();
        fs::create_dir_all(around.join("common/refs/heads")).unwrap();
        fs::write(around.join("git/HEAD"), case.head).unwrap();
        for (file, _) in case.files {
            let file = around.join(file);
            fs::create_dir_all(file.parent().unwrap()).unwrap();
            fs::write(file, "").unwrap();
        }
        if let Some(link) = case.link {
            symlink(around.join("git/target"), around.join(link)).unwrap();
        }
        let mut child = note_command(&around, case);

        let want = if case.has_unknown {
            Err(left.to_vec())
        } else {
            Ok(())
        };
        assert_eq!(clear_killed(&around.join("camp")), want, "{name}");

        let status = child.try_wait().unwrap();
        assert_eq!(status.and_then(|status| status.signal()), Some(9), "{name}");
        for (file, stays) in case.files {
            assert_eq!(around.join(file).exists(), *stays, "{name}: {file}");
        }
        if let Some(link) = case.link {
            assert!(around.join(link).is_symlink(), "{name}: {link}");
        }
        for folder in ["camp/commands", "camp/rooms"] {
            assert!(!around.join(folder).exists(), "{name}: {folder}");
        }
    }
}

#[test]
fn removes_no_lock_while_a_room_can_still_start_git() {
    let project = Project::new("doorman-room");
    let mut child = note_command(&project.around, &USUAL);
    let (camp, git) = (project.around.join("camp"), project.around.join("git"));
    fs::create_dir_all(&git).unwrap();
    fs::write(git.join("index.lock"), "").unwrap();
    // The program that makes the room holds this lock until it ends.
    let held = File::open(camp.join("rooms/one/lock")).unwrap();
    held.lock().unwrap();
    let paths = [
        git.join("index.lock"),
        camp.join("commands/one"),
        camp.join("rooms/one"),
    ];
    assert!(clear_killed(&camp).is_err());
    for path in &paths {
        assert!(path.exists(), "{path:?}");
    }

    held.unlock().unwrap();
    assert_eq!(clear_killed(&camp), Ok(()));
    for path in &paths {
        assert!(!path.exists(), "{path:?}");
    }
    assert!(!camp.join("rooms").exists());
    child.wait().unwrap();
}
