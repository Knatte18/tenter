//! Writes lists by hand, in the form that tenter writes them in.

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde_json::{Value, json};

/// Returns the text in the form that a list has it in.
pub fn raw(text: impl AsRef<[u8]>) -> Value {
    json!(STANDARD.encode(text))
}

/// Returns a place that no line decided, without a target and a content.
pub fn place(path: impl AsRef<[u8]>, kind: &str) -> Value {
    json!({"path": raw(path), "kind": kind, "decider": null, "target": null, "content": null})
}

/// Returns a place that is a symbolic link.
pub fn link(path: impl AsRef<[u8]>, target: impl AsRef<[u8]>) -> Value {
    let mut link = place(path, "link");
    link["target"] = raw(target);
    link
}

/// Returns a list that breaks no rule and holds nothing but what a fixed tent needs. Its places are on no machine.
pub fn right_list() -> Value {
    json!({
        "version": 5,
        "kind": "tent",
        "finished": {
            "version": 14,
            "places": [
                link("/bin", "usr/bin"),
                place("/p", "write"),
                place("/p-old", "read"),
                place(b"/p/\xff", "read"),
            ],
            "skipped": [],
            "folders_to_make": [],
            "files_to_make": [],
            "repositories": [],
            "warnings": [],
            "notes": [],
            "environment": [{"name": raw("EDITOR"), "value": raw("")}],
            "search_path": [raw("/usr/bin")],
            "programs": [],
            "git_commands": [raw("add"), raw("commit")],
            "outside": [],
            "start_folder": raw("/p"),
            "project_folder": raw(""),
            "protected_names": [],
            "policy_folders": [],
            "caches": [],
            "opened_in_caches": [],
            "links_out": [],
            "network": [],
            "every_address": false,
            "entries": [],
            "logins": [],
            "false_key": null,
            "home": raw(""),
            "outside_path": raw(""),
            "widest": [],
            "memory": null,
        },
        "moved": [],
        "bwrap": raw("/usr/bin/bwrap"),
        "systemd_run": null,
        "user": {"name": raw("me"), "number": 1000, "group": 1001, "home": raw("/home/me")},
        "explanation": raw(""),
        "certificates": null,
        "git": null,
        "git_settings": null,
        "git_ignored": null,
        "program": {"name": raw("true"), "path": null, "arguments": [raw("")]},
        "socket_folder": null,
        "relays": [],
        "outcome_file": null,
        "first_process_file": null,
        "at_end": null,
        "orders": null,
    })
}
