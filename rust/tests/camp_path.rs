//! Asks the program for the folder that a policy settles for its camp, and with a word that it does not know.

mod lists;
mod questions;
mod tents;

use std::fs;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::symlink;

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde_json::{Value, json};

use lists::raw;
use questions::{ask, in_project};
use tents::{Project, reason_of};

/// The question and its answers as both sides know them.
const EXAMPLE: &str = include_str!("../../examples/path-of-the-camp.json");

/// The argument that asks the question.
const WORD: &str = "path-of-the-camp";

/// A word that the program does not know, and the start of the error it gives, as both sides know them.
const UNKNOWN_WORD: &str = include_str!("../../examples/unknown-word.json");

#[test]
fn settles_the_path_or_says_why_not_in_the_agreed_form() {
    let project = Project::new("camp-path");
    let example: Value = serde_json::from_str(EXAMPLE).unwrap();
    let question = in_project(&example["question"], &project);
    let policy = project.folder.join("_tenter/policy.yaml");
    fs::create_dir_all(policy.parent().unwrap()).unwrap();
    fs::create_dir_all(project.around.join("other/inner")).unwrap();
    symlink("../other/inner", project.folder.join("way")).unwrap();
    let answer = |policy_text: &str| -> Value {
        fs::write(&policy, policy_text).unwrap();
        let ended = ask(&project, &[WORD, "9"], &question);
        assert!(ended.status.success(), "{ended:?}");
        serde_json::from_slice(&ended.stdout).unwrap()
    };

    let expected = |name: &str| in_project(&example["answers"][name], &project);
    let settled = answer("read: [.]\npath: ..\npacks: [git, default, git]");
    assert_eq!(settled, expected("settled"));
    let refused = answer("read: [.]\npath: ${env:SHOP}");
    assert_eq!(refused, expected("refused at a line"));

    // The .. after the link leads to the folder around what the link names.
    let beside = answer("path: ../way/..");
    let other = project.around.join("other");
    let other = raw(other.as_os_str().as_bytes());
    assert_eq!(beside["settled"]["path"], other, "{beside}");
    for (path, want) in [
        ("./policy.yaml", " is not a folder"),
        ("./none", "the path cannot be used: "),
    ] {
        let refusal = &answer(&format!("path: {path}"))["refusal"];
        let text = STANDARD.decode(refusal["text"].as_str().unwrap()).unwrap();
        let text = String::from_utf8(text).unwrap();
        assert!(text.contains(want), "{path}: {text}");
        assert_eq!(refusal["position"]["line"], json!(1), "{path}");
    }

    fs::remove_file(&policy).unwrap();
    fs::create_dir(&policy).unwrap();
    let ended = ask(&project, &[WORD, "9"], &question);
    let refused: Value = serde_json::from_slice(&ended.stdout).unwrap();
    assert_eq!(refused, expected("refused as a whole"));

    let without_lock = reason_of(&ask(&project, &[WORD, "8"], &question));
    assert!(without_lock.contains("the lock"), "{without_lock}");
    for wrong in [json!({}), json!({"tenter_folder": raw("/a"), "new": 1})] {
        let reason = reason_of(&ask(&project, &[WORD, "9"], &wrong));
        assert!(reason.contains("wrong form"), "{wrong}: {reason}");
    }

    let unknown: Value = serde_json::from_str(UNKNOWN_WORD).unwrap();
    let word = unknown["word"].as_str().unwrap();
    let error = unknown["error"].as_str().unwrap();
    let start = error.strip_prefix("tenter: error: ").unwrap();
    let reason = reason_of(&ask(&project, &[word], &json!({})));
    assert!(reason.starts_with(start), "{reason}");
}
