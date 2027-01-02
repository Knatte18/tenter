//! Tests the form of the finished list, its look-ups, and the search for the names that were made in its tent.

#[expect(dead_code, reason = "this file uses only a part of it")]
mod lists;
mod tents;

use std::ffi::OsStr;
use std::fs::{self, Permissions};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{PermissionsExt, symlink};
use std::path::{Path, PathBuf};

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde_json::{Value, json};

use lists::{place, raw};
use tenter::decide::find_made_names;
use tenter::finished::{Kind, List};
use tents::Project;

/// A finished list with something in every field, as it is written but for the space between its parts.
const LIST: &str = include_str!("kept/finished-list.json");

/// The names that an open address covers, which both sides judge alike.
const RULES: &str = include_str!("../../examples/rules-of-a-request.json");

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
    list["links_out"] = json!([]);
    list
}

/// Returns the paths in the folder in the form that a list has them in.
fn all_raw(folder: &Path, paths: &[&str]) -> Value {
    paths
        .iter()
        .map(|path| raw(folder.join(path).as_os_str().as_bytes()))
        .collect()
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
    // This is how the release before the line `git` wrote it.
    let mut older = with("version", json!(8));
    older.as_object_mut().unwrap().remove("git_commands");
    older.as_object_mut().unwrap().remove("outside");
    older.as_object_mut().unwrap().remove("links_out");
    older.as_object_mut().unwrap().remove("files_to_make");
    let older: List = serde_json::from_value(older).unwrap();
    assert!(older.outside.is_empty() && older.files_to_make.is_empty());
    assert!(older.links_out.is_empty() && !older.knows_links_out());
    let words: Vec<&[u8]> = older
        .git_commands
        .iter()
        .map(|one| one.as_bytes())
        .collect();
    assert_eq!(words, [b"add".as_slice(), b"commit"]);

    let mut missing = right.clone();
    missing.as_object_mut().unwrap().remove("false_key");
    let cases = [
        ("missing field", missing),
        ("unknown field", with("new", json!(1))),
        ("older version", with("version", json!(7))),
        ("newer version", with("version", json!(14))),
        ("unknown kind", with("places", json!([place("/p", "new")]))),
        ("relative path", with("places", json!([place("p", "read")]))),
        (
            "place that is an array",
            with("places", json!([[raw("/p"), "read", null, null, null]])),
        ),
        ("null for a list", with("warnings", Value::Null)),
        ("text that is not in base64", with("home", json!("A=x"))),
    ];
    for (name, wrong) in cases {
        let read = serde_json::from_value::<List>(wrong);
        assert!(read.is_err(), "{name}");
    }
    let old = include_str!("../../examples/v1.1.0/finished-list.base64");
    let cut_off = &without_space[..without_space.len() - 1];
    let cases = [
        ("cut off", cut_off.into()),
        (
            "field that is there twice",
            LIST.replacen('{', "{\"notes\": [],", 1).into_bytes(),
        ),
        ("form of v1.1.0", STANDARD.decode(old.trim()).unwrap()),
    ];
    for (name, wrong) in cases {
        let read = serde_json::from_slice::<List>(&wrong);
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
    let example: Value = serde_json::from_str(RULES).unwrap();
    let (port, below) = (&example["default_port"], &example["below"]);
    let open = raw(below["open"].as_str().unwrap());
    written["network"] = json!([{"host": open, "port": port, "decider": null}]);
    written["every_address"] = json!(false);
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

    let port = u16::try_from(port.as_u64().unwrap()).unwrap();
    for (sort, is_open) in [("covered", true), ("others", false)] {
        for host in below[sort].as_array().unwrap() {
            let host = host.as_str().unwrap().as_bytes();
            assert_eq!(list.opens_address(host, port), is_open, "{sort}: {host:?}");
            assert!(!list.opens_address(host, port + 1), "{host:?}");
        }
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
        "project/app/.git/objects",
        "project/app/.git/refs",
        "project/app/.codex",
        "project/app/.vscode",
    ]);
    fs::write(around.join("project/app/.git/HEAD"), "").unwrap();
    // The first holds the place of a missing folder in another tent, and the second in this one.
    for name in [".codex", ".vscode"] {
        let folder = around.join("project/app").join(name);
        fs::set_permissions(folder, Permissions::from_mode(0o1755)).unwrap();
    }
    let mut list = list_of(
        around,
        &[
            ("cache", "write"),
            ("gone", "write"),
            ("project", "write"),
            ("project/app/.claude", "locked"),
            ("project/app/.git", "locked"),
            ("project/app/.vscode", "locked"),
            ("project/library", "read"),
            ("project/main/.git", "locked"),
            ("project/shut", "closed-folder"),
            ("project/shut/cache", "write"),
            ("store", "write"),
        ],
    );
    let known_names = ["project/.vscode", "project/app/.git", "project/main/.git"];
    list["protected_names"] = all_raw(around, &known_names);
    let held = ["project/app/.claude", "project/app/.vscode"];
    list["folders_to_make"] = held
        .iter()
        .map(|path| json!({"path": raw(around.join(path).as_os_str().as_bytes()), "decider": null}))
        .collect();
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
    let link = |target: &str, path: &str| symlink(target, around.join(path)).unwrap();
    link("/nowhere/known", "project/known");
    link("/nowhere/old", "project/changed");
    let known = |path: &str, leads_to: &str| {
        let path = around.join(path);
        json!({"path": raw(path.as_os_str().as_bytes()), "leads_to": raw(leads_to)})
    };
    list["links_out"] = json!([
        known("project/changed", "/nowhere/old"),
        known("project/known", "/nowhere/known"),
    ]);
    let list: List = serde_json::from_value(list).unwrap();
    let before = find_made_names(&list);
    assert_eq!((before.names, before.unsearched), (vec![], vec![]));
    assert_eq!(before.links.len(), 0);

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
        "project/app/.claude",
        "project/app/.vscode/filled",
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
    let not_utf8 = around.join(OsStr::from_bytes(b"project/new\xff/.git"));
    fs::create_dir_all(&not_utf8).unwrap();
    symlink("nowhere", around.join("project/.envrc")).unwrap();
    // Nothing is looked for behind a link.
    symlink("../cache/package", around.join("project/link")).unwrap();
    // What was opened in a cache is moved away, and a link stands in its place.
    fs::rename(around.join("store/linked"), around.join("store/moved")).unwrap();
    make(&["store/moved/.git", "store/moved/inner/.git"]);
    symlink("moved", around.join("store/linked")).unwrap();
    fs::remove_file(around.join("project/changed")).unwrap();
    link("/nowhere/new", "project/changed");
    link("missing/../../../beside", "project/plain/climbs");
    link("link/../../beside", "project/through-a-link");
    link("main/.git/config", "project/to-a-lock");
    link("shut/file", "project/to-a-closed-folder");
    link("library/file", "project/to-an-open-folder");
    // The kernel goes up from the working folder of whoever asks, not from the written path.
    let beside_plain = around.join("project/plain");
    let up_from_proc = format!("/proc/self/cwd/../../..{}", beside_plain.display());
    link(&up_from_proc, "project/up-from-proc");
    link("ring", "project/ring");
    link("/nowhere", "cache/unsearched/unseen");
    let hidden = around.join("project/hidden");
    fs::set_permissions(&hidden, Permissions::from_mode(0o000)).unwrap();
    // Its names can be read, and nothing in it can be looked at.
    let listed = around.join("project/listed");
    fs::set_permissions(&listed, Permissions::from_mode(0o444)).unwrap();
    let got = find_made_names(&list);
    fs::set_permissions(&listed, Permissions::from_mode(0o755)).unwrap();
    fs::set_permissions(&hidden, Permissions::from_mode(0o755)).unwrap();
    let made = [
        "cache/mine/.idea",
        "cache/package/.git",
        "project/.envrc",
        "project/.vscode/.claude",
        "project/app/.claude",
        "project/app/.vscode",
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
    let in_folder =
        |paths: &[&str]| -> Vec<PathBuf> { paths.iter().map(|path| around.join(path)).collect() };
    let mut want = in_folder(&made);
    want.push(not_utf8);
    want.sort();
    assert_eq!(got.names, want);
    assert_eq!(got.unsearched, in_folder(&unsearched));
    let leading = [
        ("project/changed", "/nowhere/new"),
        ("project/plain/climbs", "beside"),
        ("project/through-a-link", "beside"),
        ("project/to-a-closed-folder", "project/shut/file"),
        ("project/to-a-lock", "project/main/.git/config"),
        ("project/up-from-proc", "/proc/self/cwd"),
    ];
    let want = leading.map(|(path, leads_to)| (around.join(path), around.join(leads_to)));
    let links = got.links.iter();
    let links: Vec<_> = links
        .map(|link| (link.path.as_path(), link.leads_to.as_path()))
        .collect();
    let want: Vec<_> = want
        .iter()
        .map(|(a, b)| (a.as_path(), b.as_path()))
        .collect();
    assert_eq!(links, want);
}
