//! Asks the program for the folder that a policy settles for its camp.

mod lists;
mod tents;

use std::ffi::OsStr;
use std::fs;
use std::io::Write;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::symlink;
use std::process::{Output, Stdio};

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde_json::{Value, json};

use lists::raw;
use tents::{Project, TENTER_TENT, reason_of};

/// The question and its answers as both sides know them, in the folder [`IN_EXAMPLE`].
const EXAMPLE: &str = include_str!("../../examples/path-of-the-camp.json");

/// The folder of the project in the example.
const IN_EXAMPLE: &[u8] = b"/home/me/Code/webshop";

/// Returns the value with the folder of the example replaced by that of the project in every text.
fn in_project(value: &Value, project: &Project) -> Value {
    match value {
        Value::String(text) => {
            let text = STANDARD.decode(text).expect("every text is in base64");
            match text.strip_prefix(IN_EXAMPLE) {
                Some(rest) => raw([project.folder.as_os_str().as_bytes(), rest].concat()),
                None => raw(text),
            }
        }
        Value::Object(fields) => fields
            .iter()
            .map(|(name, value)| (name.clone(), in_project(value, project)))
            .collect(),
        other => other.clone(),
    }
}

/// Asks the question with the open file of the number as the lock, and returns how the program ended.
fn ask(project: &Project, question: &Value, lock: &str) -> Output {
    // The file that is handed over has the number 9.
    fs::write(project.around.join("list.json"), "").unwrap();
    let mut program = project
        .with_an_open_file()
        .args([TENTER_TENT, "path-of-the-camp", lock])
        .env("SHOP", OsStr::from_bytes(b"web\xffshop"))
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    let mut input = program.stdin.take().unwrap();
    // A program that refuses its arguments ends without reading the question.
    let _ = input.write_all(question.to_string().as_bytes());
    drop(input);
    program.wait_with_output().unwrap()
}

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
        let ended = ask(&project, &question, "9");
        assert!(ended.status.success(), "{ended:?}");
        serde_json::from_slice(&ended.stdout).unwrap()
    };

    let expected = |name: &str| in_project(&example["answers"][name], &project);
    assert_eq!(answer("read: [.]\npath: .."), expected("settled"));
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
    let ended = ask(&project, &question, "9");
    let refused: Value = serde_json::from_slice(&ended.stdout).unwrap();
    assert_eq!(refused, expected("refused as a whole"));

    let without_lock = reason_of(&ask(&project, &question, "8"));
    assert!(without_lock.contains("the lock"), "{without_lock}");
    for wrong in [json!({}), json!({"tenter_folder": raw("/a"), "new": 1})] {
        let reason = reason_of(&ask(&project, &wrong, "9"));
        assert!(reason.contains("wrong form"), "{wrong}: {reason}");
    }
}
