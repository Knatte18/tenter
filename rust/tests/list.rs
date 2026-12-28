//! Hands lists to the program, and looks at which it refuses and why.

use std::io::Write;
use std::process::{Command, Stdio};

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde_json::{Value, json};

/// A case of a list: its name, the change that makes it from the right list, and a part of the reason it is refused with.
type Case = (&'static str, fn(&mut Value), &'static str);

/// Returns the text in the form that a list has it in.
fn raw(text: impl AsRef<[u8]>) -> Value {
    json!(STANDARD.encode(text))
}

/// Returns a place without a target and a content.
fn place(path: impl AsRef<[u8]>, kind: &str) -> Value {
    json!({"path": raw(path), "kind": kind, "target": null, "content": null})
}

/// Returns a list that breaks no rule and holds nothing but what a fixed tent needs.
fn right_list() -> Value {
    json!({
        "version": 1,
        "bwrap": raw("/usr/bin/bwrap"),
        "filter": raw([6, 0, 0, 0, 0, 0, 0xff, 0x7f]),
        "places": [
            {"path": raw("/bin"), "kind": "link", "target": raw("usr/bin"), "content": null},
            place("/p", "write"),
            place(b"/p/\xff", "read"),
            place("/p-old", "read"),
        ],
        "home": raw("/home/me"),
        "files": [{"path": raw("/etc/passwd"), "content": raw("")}],
        "environment": [{"name": raw("EDITOR"), "value": raw("")}],
        "search_path": [raw("/usr/bin")],
        "start_folder": raw("/p"),
        "program": {"name": raw("true"), "path": null, "arguments": [raw("")]},
        "socket_folder": null,
        "relays": [],
        "outcome_file": null,
        "first_process_file": null,
        "at_end": null,
        "git": null,
        "replaces_first": false,
        "read_only": false,
        "orders": null,
        "order_filter": null,
    })
}

/// Returns what the program writes about a list that it makes no tent from.
fn refusal_of(list: &str) -> String {
    let mut program = Command::new(env!("CARGO_BIN_EXE_tenter-tent"))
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

#[test]
fn refuses_a_list_that_breaks_a_rule() {
    check_refused(&[
        (
            "another version",
            |l| l["version"] = json!(2),
            "run tenter up",
        ),
        (
            "another version with a field of its own",
            |l| {
                l["version"] = json!(2);
                l["new"] = json!(1);
            },
            "version 2",
        ),
        (
            "an unknown field",
            |l| l["new"] = json!(1),
            "unknown field `new`",
        ),
        (
            "an unknown field in a place",
            |l| l["places"][1]["new"] = json!(1),
            "unknown field `new`",
        ),
        (
            "a missing target",
            |l| drop(l["places"][1].as_object_mut().unwrap().remove("target")),
            "missing field `target`",
        ),
        (
            "a missing path of the program",
            |l| drop(l["program"].as_object_mut().unwrap().remove("path")),
            "missing field `path`",
        ),
        (
            "a null that may not be",
            |l| l["places"] = json!(null),
            "null",
        ),
        (
            "an unknown kind, printed safely",
            |l| l["places"][1]["kind"] = json!("a ~\\\n\t\u{1b}\u{7f}é"),
            r"`a ~\\\x0a\x09\x1b\x7f\xc3\xa9`",
        ),
        (
            "a place written as an array",
            |l| l["places"][1] = json!([raw("/p"), "write", null, null]),
            "wrong form",
        ),
        (
            "a kind written as an object",
            |l| l["places"][1]["kind"] = json!({"read": null}),
            "wrong form",
        ),
        (
            "a link without a target",
            |l| l["places"][0]["target"] = json!(null),
            "must have a target",
        ),
        (
            "a link with an empty target",
            |l| l["places"][0]["target"] = raw(""),
            "must have a target",
        ),
        (
            "a target of another kind",
            |l| l["places"][1]["target"] = raw("a"),
            "only a link",
        ),
        (
            "a put-in without a content",
            |l| l["places"][1]["kind"] = json!("put-in"),
            "must have a content",
        ),
        (
            "a content of another kind",
            |l| l["places"][1]["content"] = raw("a"),
            "only a put-in",
        ),
        (
            "an empty filter",
            |l| l["filter"] = raw(""),
            "empty system call filter",
        ),
        (
            "text that is not base64",
            |l| l["home"] = json!("/home"),
            "wrong form",
        ),
        (
            "a path that is not full",
            |l| l["home"] = raw("home"),
            "not full",
        ),
        (
            "a path with ..",
            |l| l["home"] = raw("/home/../etc"),
            "a ..",
        ),
        ("a path with .", |l| l["home"] = raw("/home/."), "a .."),
        (
            "a path with an empty part",
            |l| l["home"] = raw("/home/"),
            "empty part",
        ),
        (
            "a path with a zero byte",
            |l| l["home"] = raw("/a\0b"),
            "zero byte",
        ),
        (
            "an argument with a zero byte",
            |l| l["program"]["arguments"] = json!([raw("a\0b")]),
            "zero byte",
        ),
        (
            "places sorted as plain text",
            |l| {
                l["places"] = json!([
                    place("/p", "read"),
                    place("/p-old", "read"),
                    place("/p/x", "read")
                ]);
            },
            "/p-old comes too late",
        ),
        (
            "a place twice",
            |l| l["places"] = json!([place(b"/p\xff", "read"), place(b"/p\xff", "write")]),
            r"/p\xff comes twice",
        ),
        (
            "a place over everything",
            |l| l["places"] = json!([place("/", "read")]),
            "of its own",
        ),
        (
            "a place over /proc",
            |l| l["places"] = json!([place("/proc", "read")]),
            "of its own",
        ),
        (
            "a place in /proc",
            |l| l["places"] = json!([place("/proc/self", "read")]),
            "of its own",
        ),
        (
            "a place over /dev",
            |l| l["places"] = json!([place("/dev", "write")]),
            "of its own",
        ),
        (
            "a place over tenter's own file",
            |l| l["places"] = json!([place("/run/tenter", "locked")]),
            "of its own",
        ),
        (
            "a place over a file that the list writes",
            |l| l["places"] = json!([place("/etc/passwd", "read")]),
            "of its own",
        ),
        (
            "a variable with = in its name",
            |l| l["environment"][0]["name"] = raw("A=B"),
            "wrong name \"A=B\"",
        ),
        (
            "a variable named PATH",
            |l| l["environment"][0]["name"] = raw("PATH"),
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
            "orders beside a program",
            |l| {
                l["orders"] = json!(3);
                l["order_filter"] = raw("a");
            },
            "both a program and orders",
        ),
        (
            "orders without a filter",
            |l| {
                l["program"] = json!(null);
                l["orders"] = json!(3);
            },
            "no filter",
        ),
        (
            "an empty filter for orders",
            |l| {
                l["program"] = json!(null);
                l["orders"] = json!(3);
                l["order_filter"] = raw("");
            },
            "empty filter for orders",
        ),
        (
            "a filter for orders without orders",
            |l| l["order_filter"] = raw("a"),
            "no orders",
        ),
        (
            "an empty path of the program",
            |l| l["program"]["path"] = raw(""),
            "empty path",
        ),
        (
            "a program without a full path that replaces the first",
            |l| l["replaces_first"] = json!(true),
            "full path",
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
fn refuses_by_name_what_is_not_built() {
    check_refused(&[
        (
            "closed-folder",
            |l| l["places"][1]["kind"] = json!("closed-folder"),
            "`closed-folder`",
        ),
        (
            "closed-file",
            |l| l["places"][1]["kind"] = json!("closed-file"),
            "`closed-file`",
        ),
        (
            "locked",
            |l| l["places"][1]["kind"] = json!("locked"),
            "`locked`",
        ),
        (
            "put-in",
            |l| {
                l["places"][1]["kind"] = json!("put-in");
                l["places"][1]["content"] = raw("");
            },
            "`put-in`",
        ),
        (
            "empty-folder",
            |l| l["places"][1]["kind"] = json!("empty-folder"),
            "`empty-folder`",
        ),
        (
            "sockets",
            |l| l["places"][1]["kind"] = json!("sockets"),
            "`sockets`",
        ),
        (
            "socket_folder",
            |l| l["socket_folder"] = raw("/s"),
            "`socket_folder`",
        ),
        ("git", |l| l["git"] = raw("/usr/bin/git"), "`git`"),
        (
            "replaces_first",
            |l| {
                l["replaces_first"] = json!(true);
                l["program"]["path"] = raw("/usr/bin/true");
            },
            "`replaces_first`",
        ),
        ("read_only", |l| l["read_only"] = json!(true), "`read_only`"),
        (
            "orders",
            |l| {
                l["program"] = json!(null);
                l["orders"] = json!(3);
                l["order_filter"] = raw("a");
            },
            "`orders`",
        ),
        (
            "outcome_file",
            |l| l["outcome_file"] = raw("/o"),
            "`outcome_file`",
        ),
        (
            "first_process_file",
            |l| l["first_process_file"] = raw("/f"),
            "`first_process_file`",
        ),
        (
            "at_end",
            |l| l["at_end"] = json!({"path": raw("/e"), "arguments": []}),
            "`at_end`",
        ),
        ("no program", |l| l["program"] = json!(null), "no `program`"),
    ]);
}

#[test]
fn takes_every_right_list() {
    let refusal = refusal_of(&right_list().to_string());
    assert_eq!(refusal, "tenter-tent cannot make a tent yet\n");

    // The tests of the Go side pin that it writes these. What is not built is refused only after the whole list is checked.
    let written_by_go = [
        include_str!("../../internal/handover/testdata/program.json"),
        include_str!("../../internal/handover/testdata/orders.json"),
    ];
    for list in written_by_go {
        let refusal = refusal_of(list);
        assert!(refusal.ends_with("cannot make yet\n"), "{refusal}");
    }
}
