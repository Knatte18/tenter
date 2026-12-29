//! Which requests the git guard takes and in which checkout, the rooms that it runs git in,
//! and what the program clears up after a killed guard.

mod lists;
#[expect(dead_code, reason = "this file uses only a part of it")]
mod questions;
mod tents;

use std::collections::BTreeMap;
use std::env;
use std::fs::{self, File, Permissions, TryLockError};
use std::io::{self, BufRead, BufReader, Write};
use std::net::Shutdown;
use std::os::fd::{AsFd, AsRawFd, OwnedFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{MetadataExt, PermissionsExt, symlink};
use std::os::unix::net::UnixStream;
use std::os::unix::process::ExitStatusExt;
use std::path::{Path, PathBuf};
use std::process::{Child, Command};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use rustix::process::Pid;
use serde_json::{Value, json};
use tenter_tent::camp::process::start_time;
use tenter_tent::guard::commands::{Tent, carry_out};
use tenter_tent::guard::git_names::git_names;
use tenter_tent::guard::judge::find_checkout;
use tenter_tent::guard::maker::Maker;
use tenter_tent::guard::pathspecs::{read_pathspec, written_of};
use tenter_tent::guard::request::read_request;
use tenter_tent::guard::rooms::{Asking, Noting, Room, Run};
use tenter_tent::guard::settings::Purpose;
use tenter_tent::guard::waiting::{Ends, MOST_PASSED_ON};
use tenter_tent::guard::your_settings::Reader;
use tenter_tent::repositories::repository;

use lists::{place, raw, right_list};
use questions::ask;
use tents::{Project, TENTER_TENT};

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
            Err("the git guard is of another version of tenter than this tent"),
        ),
        (
            "no version",
            b"{}".to_vec(),
            Err("the git guard is of another version of tenter than this tent"),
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
            request(json!({"command": "push"})),
            Err("the git guard takes no command push"),
        ),
        (
            "an option of the other command",
            request(json!({"command": "add", "options": ["--only"]})),
            Err("the git guard does not take git add --only: it takes --all, --update"),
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
                "folder": path(folder),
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
    let project = Project::new("guard-checkouts");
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
    for name in ["main/deep", "main/inner/deep", "main/made/sub"] {
        fs::create_dir_all(base.join(name)).unwrap();
    }
    fs::write(base.join("main/made/.git"), "").unwrap();
    symlink(base.join("main"), base.join("link")).unwrap();

    let places = [
        ("main", "write"),
        ("main/.git", "locked"),
        ("main/inner/.git", "locked"),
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
            Err("@/unlocked is not locked in this tent, so the git guard does not use it".into()),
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
                 so the git guard does not use it: tenter's own rule decides"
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
    let project = Project::new("guard-names");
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

/// What a room could not clear up, as the guard told it.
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
    rooms_in(project, &project.folder, places, git, bwrap, reports)
}

/// Does what `rooms` does, for a command that is asked for in the folder.
fn rooms_in(
    project: &Project,
    folder: &Path,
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
    let mut list = finished(&project.around, &places, &[]);
    list["home"] = raw("/home/me");
    list["widest"] = json!([place(project.folder.as_os_str().as_bytes(), "write")]);
    let list = list.to_string();
    let camp = project.around.join("camp");
    let maker = Maker::for_tent(Path::new(TENTER_TENT), list.as_bytes(), &camp).map_err(text)?;
    let asking = Asking {
        list: list.as_bytes(),
        git,
        bwrap,
        folder,
    };
    let reports = Arc::clone(reports);
    let noting = Noting {
        longest: Duration::from_secs(3600),
        report: Arc::new(move |words: &[u8]| {
            let words = String::from_utf8_lossy(words).into_owned();
            reports.lock().unwrap().push(words);
        }),
    };
    let checkout = repository(&project.folder).unwrap();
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
    let project = repository_beside_a_camp("guard-rooms");
    let reports = Reports::default();
    let (git_path, bwrap) = (Path::new("/usr/bin/git"), Path::new("/usr/bin/bwrap"));
    let mut room = rooms(&project, &[], git_path, bwrap, &reports).unwrap();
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

    fs::write(project.folder.join("new"), "new\n").unwrap();
    let add = Run {
        changes: true,
        ..in_room(&project, &["add", "new"])
    };
    let done = room.run(&add, &Ends::default()).unwrap();
    assert_eq!(done.code, 0, "{}", String::from_utf8_lossy(&done.errors));
    git(&project.folder, &["ls-files", "--error-unmatch", "new"]);
    assert_eq!(left_in_camp(&project, "commands"), Vec::<PathBuf>::new());
    drop(room);
    assert_eq!(left_in_camp(&project, "rooms"), Vec::<PathBuf>::new());
    assert_eq!(*reports.lock().unwrap(), Vec::<String>::new());
}

#[test]
fn kills_a_git_that_ignores_the_signal_to_end_and_removes_its_lock() {
    let project = repository_beside_a_camp("guard-stopped");
    let tools = project.around.join("tools");
    fs::create_dir(&tools).unwrap();
    let script = tools.join("git");
    // The room lets the script start no process, so it waits in the shell itself.
    fs::write(
        &script,
        "#!/bin/sh\ntrap '' TERM\n: > \"$GIT_DIR/index.lock\"\nwhile :; do :; done\n",
    )
    .unwrap();
    fs::set_permissions(&script, Permissions::from_mode(0o755)).unwrap();
    let reports = Reports::default();
    let bwrap = Path::new("/usr/bin/bwrap");
    let mut room = rooms(&project, &[("tools", "read")], &script, bwrap, &reports).unwrap();

    let lock = project.folder.join(".git/index.lock");
    // The tent ends once git has made its lock.
    let (tent, tent_lives) = io::pipe().unwrap();
    let watched = lock.clone();
    let ending = thread::spawn(move || {
        let deadline = Instant::now() + Duration::from_secs(60);
        while !watched.exists() {
            assert!(Instant::now() < deadline, "git made no lock");
            thread::sleep(Duration::from_millis(5));
        }
        drop(tent_lives);
        Instant::now()
    });
    let stopped = Run {
        changes: true,
        ..in_room(&project, &["add", "kept"])
    };
    let ends = Ends {
        tent: Some(tent.as_fd()),
        ..Ends::default()
    };
    let done = room.run(&stopped, &ends).unwrap();
    let asked = ending.join().unwrap();

    assert!(asked.elapsed() >= Duration::from_secs(2), "{done:?}");
    assert_eq!(done.code, 137, "{done:?}");
    assert!(!lock.exists());
    for folder in ["commands", "rooms"] {
        assert_eq!(left_in_camp(&project, folder), Vec::<PathBuf>::new());
    }
    assert_eq!(*reports.lock().unwrap(), Vec::<String>::new());
}

#[test]
fn tells_why_a_room_was_not_made() {
    let project = repository_beside_a_camp("guard-no-room");
    project.stand_in_for_bwrap("bwrap", "echo no room here >&2; exit 1");
    let reports = Reports::default();
    let bwrap = project.around.join("bwrap");
    let mut room = rooms(&project, &[], Path::new("/usr/bin/git"), &bwrap, &reports).unwrap();
    room.open_questions(None).unwrap();
    let got = room.ask(in_room(&project, &["ls-files"]), &[], &Ends::default());
    let got = String::from_utf8(got.unwrap_err()).unwrap();
    assert_eq!(
        got,
        "the git guard could not run git: bwrap could not make the tent: no room here"
    );
}

#[test]
fn refuses_a_closed_place_that_has_become_a_link() {
    let project = repository_beside_a_camp("guard-closed-link");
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
    let project = Project::new("guard-maker");
    let base = &project.around;
    let program = Path::new(TENTER_TENT).canonicalize().unwrap();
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
    let outside = Outside::new("guard-yours");
    let base = &outside.0;
    let home = base.join("home");
    write(
        &home.join(".config/git/config"),
        "[user]\n\tname = second\n\temail = second@example.com\n[author]\n\tname = Writer\n",
    );
    let included = format!(
        "[user]\n\tname = first\n[committer]\n\tname =\n[core]\n\tpager = less\n\
         [includeIf \"gitdir:{}/work/\"]\n\tpath = work\n",
        base.display()
    );
    write(&home.join(".gitconfig"), &included);
    write(
        &home.join("work"),
        "[user]\n\temail = work@example.com\n[core]\n\texcludesFile = ~/at-work\n",
    );
    write(
        &base.join("plain/other"),
        "[user]\n\tname = \"a \\\"b\\\" \\\\ c\"\n[core]\n\texcludesFile = ignored\n",
    );
    fs::create_dir(base.join("work")).unwrap();
    git(base, &["init", "-q", "work/shop"]);
    let shop = base.join("work/shop");
    git(&shop, &["config", "user.name", "of the repository"]);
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
        assert_eq!((&got.settings, got.unread), (want, None), "{name}");
        assert_eq!(
            yours.ignore_file(&folder).unwrap(),
            Some(base.join(ignore)),
            "{name}"
        );
    }

    let shut = home.join(".config/git/config");
    fs::set_permissions(&shut, Permissions::from_mode(0o0)).unwrap();
    let got = reader(&home, &[]).read(&base.join("plain")).unwrap();
    assert_eq!(got.settings, settings(&[("user.name", "first")]));
    let unread = String::from_utf8(got.unread.unwrap()).unwrap();
    assert!(unread.starts_with(shut.to_str().unwrap()), "{unread}");
}

#[test]
fn no_git_folder_holds_the_reading_of_your_settings_up() {
    let outside = Outside::new("guard-pipes");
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
    let project = repository_beside_a_camp("guard-settings");
    for (name, value) in [
        ("filter.a=b.clean", "cat"),
        ("filter.a=b.required", "true"),
        ("hook.named.command", "true"),
        ("hook.named.event", "pre-commit"),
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
    ] {
        let question = room.git(Purpose::Question, ["config", "--get", name]);
        let done = room.ask(question, &[], &Ends::default()).unwrap();
        assert_eq!(String::from_utf8_lossy(&done.output), want, "{name}");
    }

    let home = project.around.join("home");
    let got = room.identity(&reader(&home, &[])).unwrap_err();
    let got = String::from_utf8(got).unwrap();
    assert!(
        got.starts_with("a commit needs the setting user.name"),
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
    let project = repository_beside_a_camp("guard-attributes");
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
    let project = repository_beside_a_camp("guard-covers");
    let folder = &project.folder;
    for name in ["sub", "new/deep", "mixed"] {
        fs::create_dir_all(folder.join(name)).unwrap();
    }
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
        ("", Ok(vec!["sub", "mixed/.git", "new"])),
        ("sub", Err("sub lies in")),
        ("new/deep", Err("new/deep lies in")),
    ];
    for (asked, want) in cases {
        // Collecting the parts drops the slash that joining an empty name adds.
        let asked_in: PathBuf = folder.join(asked).components().collect();
        let reports = Reports::default();
        let mut room = rooms_in(&project, &asked_in, &[], git_path, bwrap, &reports).unwrap();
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

/// One request to the guard, and what must come of it.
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
    let project = Project::new("guard-commands");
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
            git: Path::new("/usr/bin/git"),
            bwrap: Path::new("/usr/bin/bwrap"),
            maker: Path::new(TENTER_TENT),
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

/// Returns the arguments and the messages of the guard and its daemon as both sides know them.
fn messages() -> Value {
    serde_json::from_str(include_str!(
        "../../examples/messages-of-the-git-guard.json"
    ))
    .unwrap()
}

/// The guard as a helper process, with the test in the place of the camp daemon. It is killed when this is dropped.
struct Helper {
    process: Child,
    /// `None` once the daemon has closed its socket.
    daemon: Option<BufReader<UnixStream>>,
}

impl Helper {
    /// Starts the released program for the camp of the project, with the socket as number 3, and as number 4
    /// a lock in the file `lock` beside the project.
    fn start(project: &Project) -> Self {
        let (ours, theirs) = UnixStream::pair().unwrap();
        ours.set_read_timeout(Some(Duration::from_secs(60)))
            .unwrap();
        let script =
            r#"exec 3<&0 4>"$0" </dev/null; flock -n 4 && exec setpriv --pdeathsig KILL "$@""#;
        let process = Command::new("sh")
            .args(["-c", script])
            .arg(project.around.join("lock"))
            .arg(TENTER_TENT)
            .arg(messages()["arguments"][0].as_str().unwrap())
            .arg(project.around.join("camp"))
            .arg(project.around.join(".tenter"))
            .stdin(OwnedFd::from(theirs))
            .spawn()
            .expect("sh starts");
        Self {
            process,
            daemon: Some(BufReader::new(ours)),
        }
    }

    /// Sends the message, and returns what the guard says next.
    fn tell(&mut self, message: Value) -> Value {
        self.send(message);
        let mut line = String::new();
        self.daemon.as_mut().unwrap().read_line(&mut line).unwrap();
        serde_json::from_str(&line).unwrap()
    }

    fn send(&mut self, message: Value) {
        let mut socket = self.daemon.as_ref().unwrap().get_ref();
        writeln!(socket, "{message}").unwrap();
    }
}

impl Drop for Helper {
    fn drop(&mut self) {
        // Both fail only for a process that has been waited for.
        let _ = self.process.kill();
        let _ = self.process.wait();
    }
}

/// Makes the socket folder of a tent that can write in the project, with these places beside, and returns
/// the message that has the guard serve it with the git given.
fn serve(project: &Project, name: &str, git: &Path, places: &[(&str, &str)]) -> Value {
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
    let socket_folder = project.around.join(name);
    fs::create_dir(&socket_folder).unwrap();
    let mut serve = messages()["daemon"]["serve"].take();
    serve["tent"] = raw(name);
    serve["socket_folder"] = raw(socket_folder.as_os_str().as_bytes());
    serve["git"] = raw(git.as_os_str().as_bytes());
    serve["list"] = list;
    serve
}

/// Returns the first message of a daemon whose user has a name in the settings of git.
fn first_message(project: &Project, version: u32) -> Value {
    write(
        &project.around.join("home/.gitconfig"),
        "[user]\n\tname = me\n\temail = me@example.com\n",
    );
    let home = [b"HOME=", project.around.join("home").as_os_str().as_bytes()].concat();
    let mut first = messages()["daemon"]["first"].take();
    first["version"] = json!(version);
    first["environment"] = json!([raw(home)]);
    first
}

/// Connects to the socket of the tent with the name.
fn connect(project: &Project, name: &str) -> io::Result<UnixStream> {
    // The path of a socket has a short limit, which the folder of the build can pass.
    let folder = File::open(project.around.join(name)).unwrap();
    UnixStream::connect(format!("/proc/self/fd/{}/door", folder.as_raw_fd()))
}

/// Sends the tent's request for a commit, and returns the connection that the answer comes on.
fn ask_for_commit(project: &Project, name: &str) -> UnixStream {
    let mut connection = connect(project, name).unwrap();
    let content = request(json!({
        "folder": raw(project.folder.as_os_str().as_bytes()),
        "command": "commit",
        "options": ["--allow-empty"],
        "message": raw("message"),
    }));
    connection.write_all(&content).unwrap();
    connection.shutdown(Shutdown::Write).unwrap();
    connection
}

/// Has the tent make a commit, and checks that it is made.
fn commit_through(project: &Project, name: &str) {
    let answer: Value = serde_json::from_reader(ask_for_commit(project, name)).unwrap();
    assert_eq!(answer["code"], 0, "{name}: {answer}");
}

#[test]
fn serves_the_tents_that_the_daemon_names_and_no_other() {
    let project = repository_beside_a_camp("guard-serves");
    let example = messages();
    let ready = example["helper"]["ready"].clone();
    let git_path = Path::new("/usr/bin/git");

    let mut other = Helper::start(&project);
    let answer = other.tell(first_message(&project, 2));
    assert_eq!(answer, example["helper"]["not_ready"]);
    assert_eq!(other.process.wait().unwrap().code(), Some(125));

    let mut helper = Helper::start(&project);
    assert_eq!(helper.tell(first_message(&project, 1)), ready);
    for name in ["one", "two"] {
        let serves = helper.tell(serve(&project, name, git_path, &[]));
        let mut want = example["helper"]["serves"].clone();
        want["tent"] = raw(name);
        assert_eq!(serves, want);
    }
    let mut gone = serve(&project, "gone", git_path, &[]);
    fs::remove_dir(project.around.join("gone")).unwrap();
    gone["tent"] = raw("gone");
    let serves = helper.tell(gone);
    assert!(serves["refusal"].is_string(), "{serves}");

    commit_through(&project, "one");
    commit_through(&project, "two");
    thread::scope(|scope| {
        scope.spawn(|| commit_through(&project, "one"));
        scope.spawn(|| commit_through(&project, "two"));
    });

    let mut forget = example["daemon"]["forget"].clone();
    forget["tent"] = raw("one");
    helper.send(forget);
    let deadline = Instant::now() + Duration::from_secs(60);
    while connect(&project, "one").is_ok() {
        assert!(Instant::now() < deadline, "the forgotten tent is answered");
        thread::sleep(Duration::from_millis(5));
    }
    commit_through(&project, "two");
    let count = git_output(&project.folder, &["rev-list", "--count", "HEAD"]);
    assert_eq!(String::from_utf8_lossy(&count), "6\n");

    helper.daemon = None;
    assert!(helper.process.wait().unwrap().success());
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
fn stops_git_and_clears_up_when_the_daemon_closes_its_socket() {
    let project = repository_beside_a_camp("guard-ends");
    let script = project.around.join("tools/git");
    // The room lets the script start no process, so it waits in the shell itself.
    write(
        &script,
        "#!/bin/sh\ncase \"$1\" in commit) trap '' TERM; : > \"$GIT_DIR/index.lock\"; while :; do :; done;; esac\n\
         exec /usr/bin/git \"$@\"\n",
    );
    fs::set_permissions(&script, Permissions::from_mode(0o755)).unwrap();
    let mut helper = Helper::start(&project);
    helper.tell(first_message(&project, 1));
    let serves = helper.tell(serve(&project, "one", &script, &[("tools", "read")]));
    assert_eq!(serves["refusal"], Value::Null);

    let _asker = ask_for_commit(&project, "one");
    let lock = project.folder.join(".git/index.lock");
    let deadline = Instant::now() + Duration::from_secs(60);
    while !lock.exists() {
        assert!(Instant::now() < deadline, "git made no lock");
        thread::sleep(Duration::from_millis(5));
    }
    let _silent = connect(&project, "one").unwrap();
    // The guard turns off core dumps, which also keeps its open files from being listed. So the lock is taken,
    // and no process that can be listed, such as git, has its file open.
    let lock_file = project.around.join("lock");
    let taken = File::open(&lock_file).unwrap().try_lock();
    assert!(matches!(taken, Err(TryLockError::WouldBlock)), "{taken:?}");
    assert_eq!(holders(&lock_file), Vec::<u32>::new());

    helper.daemon = None;
    let closed = Instant::now();
    assert!(helper.process.wait().unwrap().success());
    // A request has ten seconds to come, and the silent connection is not waited for.
    assert!(closed.elapsed() < Duration::from_secs(9));
    assert!(!lock.exists());
    for folder in ["commands", "rooms"] {
        assert_eq!(left_in_camp(&project, folder), Vec::<PathBuf>::new());
    }
}

/// The question and its answers as both sides know them.
const EXAMPLE: &str = include_str!("../../examples/clearing-up-after-git.json");

struct Case {
    name: &'static str,
    /// The form of the note of the command.
    version: i64,
    /// Whether a note of an unknown form lies beside it.
    has_unknown: bool,
    /// When the command began, in seconds from now.
    began: i64,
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
    let mut note = json!({
        "version": case.version,
        "git_folder": path("git"),
        "common_folder": path("common"),
        "began": (now + case.began) * 1_000_000_000,
        "latest": (now + 7200) * 1_000_000_000,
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
fn clears_up_after_a_killed_guard_and_nothing_else() {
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
                ("git/reftable/tables.list.lock", false),
                ("common/packed-refs.lock", false),
                ("common/reftable/0x01.ref.lock", false),
                ("common/refs/heads/topic.lock", false),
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
    let example: Value = serde_json::from_str(EXAMPLE).unwrap();
    let project = Project::new("guard");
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

        let mut question = example["question"].clone();
        question["camp_folder"] = raw(around.join("camp").as_os_str().as_bytes());
        let ended = ask(&project, &["clear-up-after-git"], &question);
        assert!(ended.status.success(), "{name}: {ended:?}");
        let answer: Value = serde_json::from_slice(&ended.stdout).unwrap();
        let want = if case.has_unknown { "left" } else { "cleared" };
        assert_eq!(answer, example["answers"][want], "{name}");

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
