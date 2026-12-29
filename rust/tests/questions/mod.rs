//! Asks the program the questions that `tenter` asks it, with the examples that both sides read.

use std::ffi::OsStr;
use std::fs;
use std::io::Write;
use std::os::unix::ffi::OsStrExt;
use std::process::{Output, Stdio};

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde_json::Value;

use crate::lists::raw;
use crate::tents::{Project, TENTER_TENT};

/// The folder of the project in the examples.
const IN_EXAMPLE: &[u8] = b"/home/me/Code/webshop";

/// Returns the value with the folder of the example replaced by that of the project in every text in base64.
/// Every other value stays as it is.
pub fn in_project(value: &Value, project: &Project) -> Value {
    match value {
        Value::String(text) => match STANDARD.decode(text) {
            Ok(decoded) => match decoded.strip_prefix(IN_EXAMPLE) {
                Some(rest) => raw([project.folder.as_os_str().as_bytes(), rest].concat()),
                None => value.clone(),
            },
            // A word, such as why a program is absent, is written as it is.
            Err(_) => value.clone(),
        },
        Value::Array(values) => values
            .iter()
            .map(|value| in_project(value, project))
            .collect(),
        Value::Object(fields) => fields
            .iter()
            .map(|(name, value)| (name.clone(), in_project(value, project)))
            .collect(),
        other => other.clone(),
    }
}

/// Asks the question with the arguments, and returns how the program ended.
/// A file is handed over that can stand for a lock, and has the number 9.
pub fn ask(project: &Project, arguments: &[&str], question: &Value) -> Output {
    fs::write(project.around.join("list.json"), "").unwrap();
    let mut program = project
        .with_an_open_file()
        .arg(TENTER_TENT)
        .args(arguments)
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
