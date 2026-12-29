//! Tests the form of the finished list, its look-ups, and what the program answers about a tent that is gone.

mod lists;
mod questions;
mod tents;

use std::fs::{self, Permissions};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{PermissionsExt, symlink};
use std::path::Path;

use serde_json::{Value, json};

use lists::{place, raw};
use questions::{ask, in_project};
use tenter_tent::finished::{Kind, List};
use tents::{Project, reason_of};

/// A finished list as Go writes it, but for the space between its parts.
const LIST: &str = include_str!("../../examples/finished-list.json");

/// The question about made names and its answer as both sides know them. The list is left out.
const MADE: &str = include_str!("../../examples/names-made-in-a-tent.json");

/// The question about an absent program and its answers as both sides know them. The list is left out.
const ABSENT: &str = include_str!("../../examples/absent-program.json");

/// The arguments that ask about a tent that is gone.
const ABOUT_GONE: &[&str] = &["about-a-gone-tent"];

/// Returns a finished list with these places, each of which is a path in the folder and a kind.
fn list_of(folder: &Path, places: &[(&str, &str)]) -> Value {
    let mut list: Value = serde_json::from_str(LIST).unwrap();
    list["places"] = places
        .iter()
        .map(|(path, kind)| place(folder.join(path).as_os_str().as_bytes(), kind))
        .collect();
    list["protected_names"] = json!([]);
    list["policy_folders"] = json!([]);
    list["caches"] = json!([]);
    list["opened_in_caches"] = json!([]);
    list
}

/// Returns the paths in the folder in the form that a list has them in.
fn all_raw(folder: &Path, paths: &[&str]) -> Value {
    paths
        .iter()
        .map(|path| raw(folder.join(path).as_os_str().as_bytes()))
        .collect()
}

/// Returns what the program answers to the question.
fn answer(project: &Project, question: &Value) -> Value {
    let ended = ask(project, ABOUT_GONE, question);
    assert!(ended.status.success(), "{ended:?}");
    serde_json::from_slice(&ended.stdout).unwrap()
}

#[test]
fn takes_the_finished_list_in_its_one_form() {
    let list: List = serde_json::from_str(LIST).unwrap();
    // No text in the list has a space of its own.
    let without_space: String = LIST.split_whitespace().collect();
    assert_eq!(serde_json::to_string(&list).unwrap(), without_space);

    let right: Value = serde_json::from_str(LIST).unwrap();
    let with = |field: &str, value: Value| {
        let mut list = right.clone();
        list[field] = value;
        list
    };
    let mut missing = right.clone();
    missing.as_object_mut().unwrap().remove("false_key");
    let cases = [
        ("missing field", missing),
        ("unknown field", with("new", json!(1))),
        ("another version", with("version", json!(6))),
        ("unknown kind", with("places", json!([place("/p", "new")]))),
        ("relative path", with("places", json!([place("p", "read")]))),
        (
            "place that is an array",
            with("places", json!([[raw("/p"), "read", null, null, null]])),
        ),
    ];
    for (name, wrong) in cases {
        let read = serde_json::from_value::<List>(wrong);
        assert!(read.is_err(), "{name}");
    }
}

#[test]
fn looks_up_what_the_list_says_about_a_path() {
    let top = Path::new("/");
    let mut written = list_of(
        top,
        &[
            ("bin", "link"),
            ("p", "write"),
            ("p/closed", "closed-folder"),
            ("p/closed/open", "read"),
            ("run", "sockets"),
            ("run/in", "read"),
            ("run/in/shut", "closed-file"),
            ("run/in/w", "write"),
        ],
    );
    written["widest"] = json!([place("/p", "write"), place("/p/read", "read")]);
    let list: List = serde_json::from_value(written).unwrap();

    let deciders = [
        ("/p", Some(("/p", Kind::Write))),
        ("/p/a/b", Some(("/p", Kind::Write))),
        ("/p/closed/a", Some(("/p/closed", Kind::ClosedFolder))),
        ("/p/closed/open/a", Some(("/p/closed/open", Kind::Read))),
        ("/p-old", None),
        ("/", None),
    ];
    for (path, want) in deciders {
        let decider = list.decide(path.as_bytes());
        let got = decider.map(|place| (place.path.as_bytes(), place.kind));
        let want = want.map(|(path, kind)| (path.as_bytes(), kind));
        assert_eq!(got, want, "{path}");
    }
    // Each path comes with whether it is open for writing, opens sockets, has a link and has an open place below.
    let cases = [
        ("/", [false, false, false, true]),
        ("/etc", [false, false, false, false]),
        ("/bin", [false, false, true, false]),
        ("/bin/a", [false, false, false, false]),
        ("/p/a", [true, false, true, false]),
        ("/p/read/a", [false, false, true, false]),
        ("/p/closed", [true, false, false, true]),
        ("/p/closed/a", [true, false, false, false]),
        ("/p/closed/open", [true, false, true, false]),
        ("/run/a", [false, true, true, false]),
        ("/run/in", [false, true, true, true]),
        ("/run/in/a", [false, true, true, false]),
        ("/run/in/shut", [false, false, false, false]),
        ("/run/in/w/a", [false, false, true, false]),
    ];
    for (name, want) in cases {
        let path = name.as_bytes();
        let got = [
            list.open_for_writing(path).is_some(),
            list.opens_sockets(path),
            list.has_link(path),
            list.has_open_place_below(path),
        ];
        assert_eq!(got, want, "{name}");
    }

    let entries = [
        ("api.example.com", 443, true),
        ("api.example.com", 8443, false),
        ("a.api.example.com", 443, false),
    ];
    for (host, port, is_there) in entries {
        let entry = list.entry_for(host.as_bytes(), port);
        let got = entry.map(|entry| (entry.host.as_bytes(), entry.port));
        let want = is_there.then_some((host.as_bytes(), port));
        assert_eq!(got, want, "{host}:{port}");
    }
}

#[test]
fn names_the_protected_names_that_were_made_in_a_tent() {
    let project = Project::new("made-names");
    let around = project.around.as_path();
    let make = |folders: &[&str]| {
        for folder in folders {
            fs::create_dir_all(around.join(folder)).unwrap();
        }
    };
    make(&[
        "project/main/.git",
        "project/.vscode",
        "project/library",
        "project/hidden",
        "project/shut/cache/.vscode",
        "cache/package",
        "cache/mine",
        "cache/unsearched",
        "store/mine",
        "store/theirs/unsearched",
        "store/linked/inner",
    ]);
    let mut list = list_of(
        around,
        &[
            ("cache", "write"),
            ("gone", "write"),
            ("project", "write"),
            ("project/library", "read"),
            ("project/main/.git", "locked"),
            ("project/shut", "closed-folder"),
            ("project/shut/cache", "write"),
            ("store", "write"),
        ],
    );
    list["protected_names"] = all_raw(around, &["project/.vscode", "project/main/.git"]);
    list["policy_folders"] = all_raw(around, &["cache/mine", "project", "store/mine"]);
    let caches = ["cache/unsearched", "store", "store/theirs/unsearched"];
    list["caches"] = all_raw(around, &caches);
    let opened_in_caches = [
        "store/linked",
        "store/linked/inner",
        "store/mine",
        "store/theirs",
    ];
    list["opened_in_caches"] = all_raw(around, &opened_in_caches);
    let question = json!({"list": list, "program": null});
    let nothing = json!({"names": [], "unsearched": [], "absence": null});
    assert_eq!(answer(&project, &question), nothing);

    let deep = format!("project/plain/{}.git", "d/".repeat(100));
    make(&[
        "cache/mine/.idea",
        "cache/package/.git",
        "cache/package/.vscode",
        "cache/unsearched/.git",
        "store/.git",
        "store/deep/_tenter",
        "store/mine/.idea",
        "store/theirs/deep/.git",
        "store/theirs/unsearched/.git",
        "project/.vscode/.claude",
        "project/library/.git",
        "project/listed/inner/.git",
        "project/main/.git/.vscode",
        "project/main/.vscode",
        "project/new/.git/deep/.git",
        "project/new/_tenter",
        "project/shut/.git",
        "project/shut/cache/deep/.git",
        &deep,
    ]);
    symlink("nowhere", around.join("project/.envrc")).unwrap();
    // Nothing is looked for behind a link.
    symlink("../cache/package", around.join("project/link")).unwrap();
    // What was opened in a cache is moved away, and a link stands in its place.
    fs::rename(around.join("store/linked"), around.join("store/moved")).unwrap();
    make(&["store/moved/.git", "store/moved/inner/.git"]);
    symlink("moved", around.join("store/linked")).unwrap();
    let hidden = around.join("project/hidden");
    fs::set_permissions(&hidden, Permissions::from_mode(0o000)).unwrap();
    // Its names can be read, and nothing in it can be looked at.
    let listed = around.join("project/listed");
    fs::set_permissions(&listed, Permissions::from_mode(0o444)).unwrap();
    let got = answer(&project, &question);
    fs::set_permissions(&listed, Permissions::from_mode(0o755)).unwrap();
    fs::set_permissions(&hidden, Permissions::from_mode(0o755)).unwrap();
    let made = [
        "cache/mine/.idea",
        "cache/package/.git",
        "project/.envrc",
        "project/.vscode/.claude",
        "project/main/.vscode",
        "project/new/.git",
        "project/new/_tenter",
        &deep,
        "project/shut/cache/deep/.git",
        "store/mine/.idea",
        "store/theirs/deep/.git",
    ];
    let unsearched = [
        "project/hidden",
        "project/listed/inner",
        "store/linked",
        "store/linked/inner",
    ];
    let want = json!({
        "names": all_raw(around, &made),
        "unsearched": all_raw(around, &unsearched),
        "absence": null,
    });
    assert_eq!(got, want);
}

#[test]
fn answers_about_a_gone_tent_in_the_agreed_form() {
    let project = Project::new("gone-tent");
    let read = |example: &str| in_project(&serde_json::from_str(example).unwrap(), &project);
    let made = read(MADE);
    for name in [b"new".as_slice(), b"new\xff"] {
        let folder = project.folder.join(std::ffi::OsStr::from_bytes(name));
        fs::create_dir_all(folder.join(".git")).unwrap();
    }
    let closed = project.folder.join("closed");
    fs::create_dir(&closed).unwrap();
    fs::set_permissions(&closed, Permissions::from_mode(0o000)).unwrap();
    let mut question = made["question"].clone();
    question["list"] = list_of(&project.around, &[("project", "write")]);
    let got = answer(&project, &question);
    fs::set_permissions(&closed, Permissions::from_mode(0o755)).unwrap();
    assert_eq!(got, made["answers"]["made"]);

    let absent = read(ABSENT);
    let list = question["list"].clone();
    question = absent["question"].clone();
    question["list"] = list;
    assert_eq!(answer(&project, &question), absent["answers"]["unknown"]);
    let skipped = json!([{"position": null, "in_policy": true, "key": raw("commands"),
        "text": question["program"], "reason": raw("")}]);
    question["list"]["skipped"] = skipped;
    let listed = answer(&project, &question);
    assert_eq!(listed, absent["answers"]["listed but missing"]);
    // Every machine that runs the tests has this program in PATH.
    question["program"] = raw("sh");
    let not_listed = answer(&project, &question);
    assert_eq!(not_listed, absent["answers"]["not listed"]);

    for wrong in [
        json!({}),
        json!({"list": [], "program": null}),
        json!({"list": question["list"]}),
    ] {
        let reason = reason_of(&ask(&project, ABOUT_GONE, &wrong));
        assert!(reason.contains("wrong form"), "{wrong}: {reason}");
    }
}
