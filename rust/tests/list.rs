//! Hands lists to the program, and looks at which it refuses and why.

mod lists;

use std::io::Write;
use std::process::{Command, Stdio};

use serde_json::{Value, json};

use lists::{place, raw, right_list};

/// A case of a list: its name, the change that makes it from the right list, and a part of the reason it is refused with.
type Case = (&'static str, fn(&mut Value), &'static str);

/// Returns what the program writes about a list that it makes no tent from.
fn refusal_of(list: &str) -> String {
    let mut program = Command::new(env!("CARGO_BIN_EXE_tenter"))
        .args(["make", "/dev/stdin"])
        .stdin(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .expect("the program starts");
    let mut input = program.stdin.take().expect("the input is a pipe");
    input
        .write_all(list.as_bytes())
        .expect("the program reads the list");
    drop(input);
    let ended = program.wait_with_output().expect("the program ends");
    let written = String::from_utf8(ended.stderr).expect("the program writes only ASCII");
    assert_eq!(ended.status.code(), Some(125), "{written}");
    let reason = written.strip_prefix("tenter: error: ");
    reason.expect("the program says who refuses").to_owned()
}

/// Checks that each case is refused with its reason.
fn check_refused(cases: &[Case]) {
    for (name, change, want) in cases {
        let mut list = right_list();
        change(&mut list);
        let refusal = refusal_of(&list.to_string());
        assert!(refusal.contains(want), "{name}: {refusal}");
    }
}

/// Changes the list so that these are its only places.
fn set_places(list: &mut Value, places: Value) {
    list["finished"]["places"] = places;
}

/// Returns a place that the right list can be written in.
fn writable(list: &mut Value) -> &mut Value {
    &mut list["finished"]["places"][1]
}

#[test]
fn refuses_a_list_in_another_form() {
    check_refused(&[
        (
            "another version",
            |l| l["version"] = json!(1),
            "run tenter up",
        ),
        (
            "another version with a field of its own",
            |l| {
                l["version"] = json!(6);
                l["new"] = json!(1);
            },
            "version 6",
        ),
        (
            "another version of the finished list",
            |l| l["finished"]["version"] = json!(6),
            "the finished list has version 6",
        ),
        (
            "an unknown field",
            |l| l["new"] = json!(1),
            "unknown field `new`",
        ),
        (
            "an unknown field in a place",
            |l| writable(l)["new"] = json!(1),
            "unknown field `new`",
        ),
        (
            "a missing target",
            |l| drop(writable(l).as_object_mut().unwrap().remove("target")),
            "missing field `target`",
        ),
        (
            "a missing group of the user",
            |l| drop(l["user"].as_object_mut().unwrap().remove("group")),
            "missing field `group`",
        ),
        (
            "a missing path of the program",
            |l| drop(l["program"].as_object_mut().unwrap().remove("path")),
            "missing field `path`",
        ),
        (
            "a null that may not be",
            |l| set_places(l, json!(null)),
            "null",
        ),
        (
            "an unknown kind of tent",
            |l| l["kind"] = json!("room"),
            "`room`",
        ),
        (
            "an unknown kind of place, printed safely",
            |l| writable(l)["kind"] = json!("a ~\\\n\t\u{1b}\u{7f}é"),
            r"`a ~\\\x0a\x09\x1b\x7f\xc3\xa9`",
        ),
        (
            "a user written as an array",
            |l| l["user"] = json!([raw("me"), 1000, 1001, raw("/home/me")]),
            "wrong form",
        ),
        (
            "a place written as an array",
            |l| *writable(l) = json!([raw("/p"), "write", null, null, null]),
            "wrong form",
        ),
        (
            "a kind written as an object",
            |l| writable(l)["kind"] = json!({"read": null}),
            "wrong form",
        ),
        (
            "text that is not base64",
            |l| l["bwrap"] = json!("/home"),
            "wrong form",
        ),
    ]);

    let right = right_list();
    for field in right.as_object().unwrap().keys() {
        let mut list = right.clone();
        list.as_object_mut().unwrap().remove(field);
        let refusal = refusal_of(&list.to_string());
        let want = format!("missing field `{field}`");
        assert!(refusal.contains(&want), "without {field}: {refusal}");
    }

    let twice = right.to_string().replacen('{', r#"{"git":null,"#, 1);
    let refusal = refusal_of(&twice);
    assert!(refusal.contains("duplicate field `git`"), "{refusal}");
}

#[test]
fn refuses_a_list_that_breaks_a_rule_about_paths_and_places() {
    check_refused(&[
        (
            "a link without a target",
            |l| l["finished"]["places"][0]["target"] = json!(null),
            "must have a target",
        ),
        (
            "a link with an empty target",
            |l| l["finished"]["places"][0]["target"] = raw(""),
            "must have a target",
        ),
        (
            "a target of another kind",
            |l| writable(l)["target"] = raw("a"),
            "only a link",
        ),
        (
            "a put-in without a content",
            |l| writable(l)["kind"] = json!("put-in"),
            "must have a content",
        ),
        (
            "a content of another kind",
            |l| writable(l)["content"] = raw("a"),
            "only a put-in",
        ),
        (
            "a path that is not full",
            |l| l["bwrap"] = raw("home"),
            "not full",
        ),
        (
            "a home folder whose path is not full",
            |l| l["user"]["home"] = raw("home"),
            "not full",
        ),
        (
            "a path with ..",
            |l| l["bwrap"] = raw("/home/../etc"),
            "a ..",
        ),
        ("a path with .", |l| l["bwrap"] = raw("/home/."), "a .."),
        (
            "a path with an empty part",
            |l| l["bwrap"] = raw("/home/"),
            "empty part",
        ),
        (
            "a path with a zero byte",
            |l| l["bwrap"] = raw("/a\0b"),
            "zero byte",
        ),
        (
            "an argument with a zero byte",
            |l| l["program"]["arguments"] = json!([raw("a\0b")]),
            "zero byte",
        ),
        (
            "a place twice, with another between",
            |l| {
                let places = [
                    (&b"/p\xff"[..], "read"),
                    (b"/p", "read"),
                    (b"/p\xff", "write"),
                ];
                set_places(
                    l,
                    places
                        .map(|(path, kind)| place(path, kind))
                        .into_iter()
                        .collect(),
                );
            },
            r"/p\xff comes twice",
        ),
        (
            "a place over everything",
            |l| set_places(l, json!([place("/", "read")])),
            "of its own",
        ),
        (
            "a place over /proc",
            |l| set_places(l, json!([place("/proc", "read")])),
            "of its own",
        ),
        (
            "a place in /proc",
            |l| set_places(l, json!([place("/proc/self", "read")])),
            "of its own",
        ),
        (
            "a place over /dev",
            |l| set_places(l, json!([place("/dev", "write")])),
            "of its own",
        ),
        (
            "a place over tenter's own file",
            |l| set_places(l, json!([place("/run/tenter", "locked")])),
            "of its own",
        ),
        (
            "a place over a file that each tent has",
            |l| set_places(l, json!([place("/etc/passwd", "read")])),
            "of its own",
        ),
    ]);
}

#[test]
fn refuses_a_list_that_breaks_a_rule_about_what_runs() {
    check_refused(&[
        (
            "a variable with = in its name",
            |l| l["finished"]["environment"][0]["name"] = raw("A=B"),
            "wrong name \"A=B\"",
        ),
        (
            "a variable named PATH",
            |l| l["finished"]["environment"][0]["name"] = raw("PATH"),
            "wrong name \"PATH\"",
        ),
        (
            "a relay without a socket folder",
            |l| l["relays"] = json!([{"port": 1, "socket": raw("proxy")}]),
            "no socket folder",
        ),
        (
            "a relay that leads out of the socket folder",
            |l| {
                l["socket_folder"] = raw("/s");
                l["relays"] = json!([{"port": 1, "socket": raw("../proxy")}]);
            },
            "not a name",
        ),
        (
            "two relays with one port",
            |l| {
                l["socket_folder"] = raw("/s");
                l["relays"] =
                    json!([{"port": 1, "socket": raw("a")}, {"port": 1, "socket": raw("b")}]);
            },
            "two relays",
        ),
        (
            "an empty path of the program",
            |l| l["program"]["path"] = raw(""),
            "empty path",
        ),
        (
            "a tent with orders",
            |l| l["orders"] = json!(3),
            "only a room for questions takes orders",
        ),
        (
            "a tent with a moved place",
            |l| {
                l["moved"] =
                    json!([{"source": raw("/a"), "path": raw("/b"), "can_be_changed": true}]);
            },
            "only a room for the command has something at another path",
        ),
        (
            "a room for the command with orders",
            |l| {
                l["kind"] = json!("room-for-the-command");
                l["program"]["path"] = raw("/usr/bin/true");
                l["orders"] = json!(3);
            },
            "only a room for questions takes orders",
        ),
        (
            "a room for the command whose program has no full path",
            |l| l["kind"] = json!("room-for-the-command"),
            "a program with a full path",
        ),
        (
            "a room for the command without a program",
            |l| {
                l["kind"] = json!("room-for-the-command");
                l["program"] = json!(null);
            },
            "a program with a full path",
        ),
        (
            "a room for questions with a program",
            |l| {
                l["kind"] = json!("room-for-questions");
                l["orders"] = json!(3);
            },
            "has no program",
        ),
        (
            "a room for questions without orders",
            |l| {
                l["kind"] = json!("room-for-questions");
                l["program"] = json!(null);
            },
            "has a socket for orders",
        ),
        (
            "a limit on memory that nothing sets",
            |l| l["finished"]["memory"] = json!({"mebibytes": 100, "decider": null}),
            "a limit on memory and the program that sets it, or neither",
        ),
    ]);
}

#[test]
fn takes_every_right_list() {
    // The places are opened only after the whole list is checked, and this one is on no machine.
    let refusal = refusal_of(&right_list().to_string());
    assert!(
        refusal.contains("the place /p cannot be opened"),
        "{refusal}"
    );

    // This is the list of a tent as tenter writes it, with something in each field.
    let refusal = refusal_of(include_str!("kept/program.json"));
    assert!(
        refusal.contains("the place /run/user/1000/tenter/s cannot be opened"),
        "{refusal}"
    );

    // The socket is looked for only after the whole list is checked too.
    check_refused(&[
        (
            "a room for the command",
            |l| {
                l["kind"] = json!("room-for-the-command");
                l["program"]["path"] = raw("/usr/bin/true");
            },
            "the place /p cannot be opened",
        ),
        (
            "a room for the command with a moved place",
            |l| {
                l["kind"] = json!("room-for-the-command");
                l["program"]["path"] = raw("/usr/bin/true");
                set_places(l, json!([]));
                l["moved"] =
                    json!([{"source": raw("/p/a"), "path": raw("/b"), "can_be_changed": true}]);
            },
            "the place /p/a cannot be opened",
        ),
        (
            "a room for questions",
            |l| {
                l["kind"] = json!("room-for-questions");
                l["program"] = json!(null);
                l["orders"] = json!(3);
                set_places(l, json!([]));
            },
            "the socket for orders, number 3, is not open",
        ),
    ]);
}
