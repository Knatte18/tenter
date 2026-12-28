//! Writes lists by hand, in the form that Go writes them in.

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde_json::{Value, json};

/// Returns the text in the form that a list has it in.
pub fn raw(text: impl AsRef<[u8]>) -> Value {
    json!(STANDARD.encode(text))
}

/// Returns a place without a target and a content.
pub fn place(path: impl AsRef<[u8]>, kind: &str) -> Value {
    json!({"path": raw(path), "kind": kind, "target": null, "content": null})
}

/// Returns a place that is a symbolic link.
pub fn link(path: impl AsRef<[u8]>, target: impl AsRef<[u8]>) -> Value {
    json!({"path": raw(path), "kind": "link", "target": raw(target), "content": null})
}

/// Returns a list that breaks no rule and holds nothing but what a fixed tent needs. Its places are on no machine.
pub fn right_list() -> Value {
    json!({
        "version": 1,
        "bwrap": raw("/usr/bin/bwrap"),
        "filter": raw([6, 0, 0, 0, 0, 0, 0xff, 0x7f]),
        "places": [
            link("/bin", "usr/bin"),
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
