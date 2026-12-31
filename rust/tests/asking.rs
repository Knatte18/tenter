//! Tests what an agent can ask for, how proposals wait in `.tenter`, and how an approved line gets into the policy.

#[expect(dead_code, reason = "this file uses only a part of it")]
mod lists;
mod tents;

use std::fs::{self, Permissions};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{PermissionsExt, symlink};

use serde::de::DeserializeOwned;
use serde_json::{Value, json};

use lists::raw;
use tenter::ask::{Bounds, Change, Line, NotChanged, Proposal, Proposals};
use tenter::decide::{ListQuestion, Unread, read_list};
use tents::Project;

/// Returns the value that a list holds in this form.
fn taken<T: DeserializeOwned>(value: Value) -> T {
    serde_json::from_value(value).unwrap()
}

/// Returns a proposal of the address from a tent that was started in `/p`.
fn proposal_of(address: &str) -> Proposal {
    let line = Line::new("network", address).unwrap();
    Proposal::new(line, "it is needed", taken(raw("/p"))).unwrap()
}

/// Returns what the policy with these lines says about what can be asked for.
/// In them and in `PATH`, `BASE` is the folder around the project.
fn bounds_of(project: &Project, lines: &str) -> Bounds {
    let base = project.around.to_str().unwrap();
    let tenter_folder = project.folder.join("_tenter");
    let policy = format!("path: ..\n{}\n", lines.replace("BASE", base));
    fs::write(tenter_folder.join("policy.yaml"), policy).unwrap();
    let full = |path: &str| raw(project.around.join(path).as_os_str().as_bytes());
    let question = ListQuestion {
        tenter_folder: taken(full("project/_tenter")),
        project_folder: taken(full("project")),
        start_folder: taken(full("project")),
        runtime_folder: taken(full("runtime")),
        user: taken(raw("me")),
        only_write: None,
        without: Vec::new(),
        own_programs: Vec::new(),
        false_key: None,
        with_uncopied: false,
    };
    let variable = |name: &str| match name {
        "HOME" => Some(format!("{base}/home").into_bytes()),
        "PATH" => Some(format!("{base}/programs/bin").into_bytes()),
        _ => None,
    };
    let read = match read_list(&question, &variable) {
        Ok(read) => read,
        Err(Unread::Refused(reason)) => panic!("{}", String::from_utf8_lossy(&reason.words())),
        Err(Unread::Unready { missing, .. }) => panic!("no copy of {missing:?}"),
    };
    if let Err(refused) = &read.list {
        panic!("{}", String::from_utf8_lossy(&refused.words()));
    }
    Bounds::of_policy(read).unwrap()
}

#[test]
fn takes_one_value_and_a_reason_that_show_as_they_are() {
    let longest = format!("/{}", "a".repeat(200 - "read: [/]".len()));
    let too_long = format!("{longest}a");
    let cases = [
        ("network", "nuget.org", Some("network: [nuget.org]")),
        ("network", "nuget.org:8443", None),
        ("commands", "jq", Some("commands: [jq]")),
        (
            "read",
            "/usr/share/a guide",
            Some("read: ['/usr/share/a guide']"),
        ),
        ("write", "~/notes", Some("write: [~/notes]")),
        ("read", longest.as_str(), None),
    ];
    for (key, value, text) in cases {
        let line = Line::new(key, value).unwrap();
        assert_eq!((line.key(), line.value()), (key, value));
        assert!(text.is_none_or(|text| line.text() == text), "{line:?}");
    }
    let refused = [
        ("env", "TOKEN"),
        ("packs", "dotnet"),
        ("network", "nuget.org, nrk.no"),
        ("network", "*.org"),
        ("read", "docs"),
        ("read", "/usr/*"),
        ("write", "${HOME}/notes"),
        ("read", "/usr/a\nwrite: [/]"),
        ("commands", "jq\u{1b}[2K"),
        ("read", "/usr/\u{202e}a"),
        ("read", "/usr/a\u{fe0f}"),
        ("read", too_long.as_str()),
    ];
    for (key, value) in refused {
        assert!(Line::new(key, value).is_err(), "{key}: {value:?}");
    }
    for key in ["network", "commands", "read", "write"] {
        let reason = Line::new(key, "").unwrap_err();
        assert!(reason.contains("the value is empty"), "{key}: {reason}");
    }

    let reasons = [
        ("å".repeat(200), true),
        ("å".repeat(201), false),
        (" ".to_owned(), false),
        ("one\ntwo".to_owned(), false),
        ("a\u{7}".to_owned(), false),
    ];
    for (reason, is_taken) in reasons {
        let line = Line::new("commands", "jq").unwrap();
        let proposal = Proposal::new(line, &reason, taken(raw("/p")));
        assert_eq!(proposal.is_ok(), is_taken, "{reason:?}");
    }
}

#[test]
fn judges_what_a_line_would_open_and_says_it_in_plain_words() {
    let project = Project::new("asking-bounds");
    let at = |path: &str| project.around.join(path);
    let folders = [
        "project/_tenter/packs",
        "project/secret",
        "home/notes",
        "keys",
        "shut",
        "programs/bin",
        "data",
        "shared/sub",
        "runtime",
    ];
    for folder in folders {
        fs::create_dir_all(at(folder)).unwrap();
    }
    fs::write(at("project/_tenter/packs/default.yaml"), "commands: []\n").unwrap();
    fs::write(at("keys/login.json"), "{}").unwrap();
    symlink(at("home"), at("way-home")).unwrap();
    symlink("notes", at("home/papers")).unwrap();
    symlink(at("project"), at("home/work")).unwrap();
    for program in ["listed", "tool"] {
        let file = at("programs/bin").join(program);
        fs::write(&file, "").unwrap();
        fs::set_permissions(&file, Permissions::from_mode(0o755)).unwrap();
    }
    let bounds = bounds_of(
        &project,
        "write: [.]\nread: [BASE/shared, BASE/later]\nexclude: [./secret, BASE/shut, BASE/data/later-shut, BASE/data/later-folder/]\ncommands: [listed]\n\
         network: [open.example, {address: api.example.com, via: API_URL, allow: [GET /], \
         login: {file: BASE/keys/login.json, key: token}}]",
    );
    // The last of each is a part of the reason, and is empty for a line that can be asked for.
    let cases = [
        ("network", "api.example.com", "has rules"),
        ("network", "api.example.com:80", ""),
        ("network", "nuget.org", ""),
        ("commands", "jq", ""),
        ("read", "/", "home folder"),
        ("read", "BASE", "home folder"),
        ("read", "~", "home folder"),
        ("read", "BASE/way-home", "home folder"),
        ("read", "~/notes", ""),
        ("read", "BASE/way-home/notes", ""),
        ("read", "/run", "/run"),
        ("write", "/run/user", "/run"),
        ("read", "/etc/tenter", "tenter makes"),
        ("read", "~/.tenter/log", "protects"),
        ("read", "BASE/data/_tenter", "protects"),
        ("write", "BASE/data/.git/hooks", "protects"),
        ("read", "BASE/keys", "a login"),
        ("read", "BASE/keys/login.json", "a login"),
        ("read", "BASE/shut", "closed"),
        ("write", "BASE/shut/new", "closed"),
        ("write", "BASE/data/later-shut", "closed"),
        ("read", "BASE/data/later-folder", "closed"),
        ("read", "BASE/project/secret/in", "closed"),
        ("write", "BASE/programs", "finds programs in"),
        ("write", "BASE/programs/bin/new", "finds programs in"),
        ("read", "BASE/programs", ""),
        ("write", "BASE/data/new", ""),
    ];
    let base = project.around.to_str().unwrap();
    for (key, value, want) in cases {
        let line = Line::new(key, &value.replace("BASE", base)).unwrap();
        match bounds.check(&line) {
            Ok(()) => assert_eq!(want, "", "{key}: {value} is taken"),
            Err(reason) => assert!(
                !want.is_empty() && reason.contains(want),
                "{key}: {value}: {reason}"
            ),
        }
    }

    // The last of each is a part of what the user is told.
    let meanings = [
        (
            "network",
            "NuGet.org",
            "reach nuget.org and every name below it, once they are started again",
        ),
        ("network", "open.example:80", "below it on port 80,"),
        ("network", "A.open.example", "is open already"),
        ("commands", "tool", "run tool, once"),
        ("commands", "listed", "is open already"),
        ("commands", "absent", "No program absent is found"),
        ("read", "~/notes", "read ~/notes and what lies in it, once"),
        (
            "read",
            "~/papers",
            "read ~/papers, which leads to ~/notes, and what lies in it, once",
        ),
        (
            "write",
            "BASE/way-home/notes",
            "read and change BASE/way-home/notes, which leads to ~/notes, and",
        ),
        (
            "read",
            "~/work",
            "~/work leads to BASE/project, which is open for writing already, \
             and this line would win over that and close it for writing",
        ),
        ("read", "~/gone", "~/gone does not exist now, so"),
        ("write", "~/gone", "tenter makes a folder there"),
        ("read", "BASE/shared/in", "is open already, and nothing"),
        ("read", "BASE/project", "is open already, so"),
        ("write", "BASE/project", "is open already, so"),
        (
            "write",
            "BASE/shared",
            "BASE/shared stays closed for writing",
        ),
        ("write", "BASE/later", "BASE/later stays closed for writing"),
        (
            "write",
            "BASE/shared/sub",
            "read and change BASE/shared/sub and",
        ),
    ];
    for (key, value, want) in meanings {
        let line = Line::new(key, &value.replace("BASE", base)).unwrap();
        let meaning = String::from_utf8(bounds.meaning(&line)).unwrap();
        let want = want.replace("BASE", base);
        assert!(meaning.contains(&want), "{key}: {value}: {meaning}");
        let is_open = bounds.opened_already(&line).is_some();
        assert_eq!(is_open, want.contains("open already"), "{key}: {value}");
    }

    let open = bounds_of(&project, "network: all");
    let line = Line::new("network", "nuget.org").unwrap();
    assert_eq!(open.opened_already(&line), Some("is open already"));
}

#[test]
fn gives_each_proposal_a_new_number_and_keeps_only_so_many() {
    let project = Project::new("asking-numbers");
    let records = project.around.join(".tenter");
    let proposals = Proposals::in_records(records.clone());
    assert!(proposals.numbers().unwrap().is_empty());
    for number in 1..=20 {
        assert_eq!(proposals.add(b"one", &proposal_of("a.example")), Ok(number));
    }
    let refused = proposals.add(b"one", &proposal_of("a.example"));
    assert!(refused.unwrap_err().contains("of this tent"));
    assert_eq!(proposals.add(b"two", &proposal_of("b.example")), Ok(21));
    let read = proposals.read(21).unwrap();
    assert_eq!(read.line.text(), "network: [b.example]");
    assert_eq!(read.reason(), "it is needed");
    assert_eq!(read.folder.as_bytes(), b"/p");

    // While `last-proposal` is whole, an answered number does not come back,
    // also when no proposal is left and another process gives the next.
    for number in proposals.numbers().unwrap() {
        proposals.remove(number).unwrap();
    }
    let later = Proposals::in_records(records.clone());
    assert_eq!(later.add(b"one", &proposal_of("a.example")), Ok(22));

    // A file without a number stops nobody, and something else in its place is named with what to do.
    let last = records.join("last-proposal");
    for (content, number) in [(b"".as_slice(), 23), (b"2x", 24), (b"\xff", 25)] {
        fs::write(&last, content).unwrap();
        let added = later.add(b"one", &proposal_of("a.example"));
        assert_eq!(added, Ok(number), "{content:?}");
    }
    fs::remove_file(&last).unwrap();
    fs::create_dir(&last).unwrap();
    let refused = later.add(b"one", &proposal_of("a.example")).unwrap_err();
    let path = last.to_str().unwrap();
    assert!(
        refused.contains(path) && refused.contains("must be removed"),
        "{refused}"
    );
    fs::remove_dir_all(&records).unwrap();
    assert_eq!(later.add(b"one", &proposal_of("a.example")), Ok(1));

    for number in 2..=100 {
        let tent = format!("tent-{}", number / 20);
        assert_eq!(
            later.add(tent.as_bytes(), &proposal_of("a.example")),
            Ok(number)
        );
    }
    let refused = later.add(b"new", &proposal_of("a.example"));
    assert!(refused.unwrap_err().contains("in this camp"));
}

#[test]
fn trusts_no_file_of_a_proposal() {
    let project = Project::new("asking-files");
    let records = project.around.join(".tenter");
    let proposals = Proposals::in_records(records.clone());
    proposals.add(b"one", &proposal_of("a.example")).unwrap();
    let file = proposals.file(1);
    let right: Value = serde_json::from_slice(&fs::read(&file).unwrap()).unwrap();
    let with = |field: &str, value: Value| {
        let mut changed = right.clone();
        changed[field] = value;
        changed.to_string()
    };
    let cases = [
        ("another version", with("version", json!(2))),
        ("unknown field", with("new", json!(1))),
        ("another key", with("key", json!("env"))),
        (
            "more than one value",
            with("value", json!("a.example, b.example")),
        ),
        ("reason over two lines", with("reason", json!("one\ntwo"))),
        ("folder that is no full path", with("folder", raw("p"))),
        ("cut off", right.to_string().replace('}', "")),
        ("too long", right.to_string() + &" ".repeat(64 << 10)),
    ];
    for (name, content) in cases {
        fs::write(&file, content).unwrap();
        assert!(proposals.read(1).is_err(), "{name}");
    }

    let target = project.around.join("target");
    fs::write(&target, right.to_string()).unwrap();
    fs::remove_file(&file).unwrap();
    symlink(&target, &file).unwrap();
    assert!(proposals.read(1).is_err(), "a link is followed");
    proposals.remove(1).unwrap();
    assert_eq!(fs::read_to_string(&target).unwrap(), right.to_string());

    // A folder that is a link leads nowhere either.
    fs::remove_dir(records.join("proposals")).unwrap();
    symlink(&project.folder, records.join("proposals")).unwrap();
    assert!(proposals.add(b"one", &proposal_of("a.example")).is_err());
    assert_eq!(fs::read_dir(&project.folder).unwrap().count(), 0);
}

#[test]
fn changes_the_policy_in_one_move_or_leaves_it_as_it_is() {
    const OLD: &str = "path: ..\nread: [/a] # why\n";
    let project = Project::new("asking-changes");
    let (policy, file) = (
        project.folder.join("policy.yaml"),
        project.folder.join("shared.yaml"),
    );
    let line = Line::new("read", "/b").unwrap();
    fs::write(&file, OLD).unwrap();
    fs::set_permissions(&file, Permissions::from_mode(0o640)).unwrap();
    symlink("shared.yaml", &policy).unwrap();

    let change = Change::of(&policy, &line).unwrap();
    let saved = format!("{OLD}write: [.]\n");
    fs::write(&file, &saved).unwrap();
    assert!(matches!(change.make(), Err(NotChanged::Meanwhile)));
    assert_eq!(fs::read_to_string(&file).unwrap(), saved);

    let change = Change::of(&policy, &line).unwrap();
    change.make().unwrap();
    let want = "path: ..\nread: [/a, /b] # why\nwrite: [.]\n";
    assert_eq!(fs::read_to_string(&file).unwrap(), want);
    assert!(fs::symlink_metadata(&policy).unwrap().is_symlink());
    let mode = fs::metadata(&file).unwrap().permissions().mode();
    assert_eq!(mode & 0o777, 0o640);

    let address = Line::new("network", "nuget.org").unwrap();
    fs::write(&file, "path: ..\nnetwork: all\n").unwrap();
    let unclear = Change::of(&policy, &address);
    assert!(matches!(unclear, Err(NotChanged::Unclear)));
    assert_eq!(fs::read_dir(&project.folder).unwrap().count(), 2);
}
