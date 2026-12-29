//! Looks at what `tenter-tent` tells about a tent in files, and at the command that it becomes at the end.

mod lists;
mod tents;

use std::env;
use std::ffi::OsStr;
use std::fs::{self, File};
use std::io::{BufRead, BufReader, Read};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::process::ExitStatusExt;
use std::path::{Path, PathBuf};
use std::process::Stdio;

use rustix::process::{Pid, Signal, kill_process};
use serde_json::{Value, json};

use lists::raw;
use tents::{Project, USUAL_LIMITS, reason_of};

/// Shows what the command at the end was started with: its arguments, limit, environment, folder and open files.
const SHOW_START: &str = r#"
echo "$1 $2 $(ulimit -Sn) $KEPT $(pwd)"
readlink /proc/$$/fd/9
ls /proc/$$/fd | tr '\n' ' '
"#;

/// The outcome of a program that ended with 7, which a test in Go reads too.
const OUTCOME_OF_V1_1_0: &str = include_str!("../../examples/v1.1.0/outcome.json");

/// Adds the files that a tent is told about in and a command for the end to the list.
/// The command writes `end` and the exit code. Returns the outcome file and the first process file.
fn tell_in_files(project: &Project, list: &mut Value) -> (PathBuf, PathBuf) {
    let outcome = project.around.join("outcome");
    let first_process = project.around.join("first-process");
    list["outcome_file"] = raw(outcome.as_os_str().as_bytes());
    list["first_process_file"] = raw(first_process.as_os_str().as_bytes());
    list["at_end"] = at_end("echo end $1", &[]);
    (outcome, first_process)
}

/// Returns a command for the end that runs a shell script with the arguments.
fn at_end(script: &str, arguments: &[&str]) -> Value {
    let mut all = vec![raw("-c"), raw(script), raw("sh")];
    all.extend(arguments.iter().map(raw));
    json!({"path": raw("/usr/bin/sh"), "arguments": all})
}

/// Returns the content of an outcome file of the kind, with these fields and nothing in the others.
fn outcome(kind: &str, fields: Value) -> Value {
    let mut all = json!({
        "version": 1, "kind": kind, "exit_code": null, "name": null, "path": null, "text": null, "number": null,
    });
    for (name, value) in fields.as_object().unwrap() {
        all[name] = value.clone();
    }
    all
}

/// Returns the JSON in the file.
fn read_json(file: &Path) -> Value {
    serde_json::from_slice(&fs::read(file).unwrap()).unwrap()
}

#[test]
fn the_end_is_told_in_a_file_and_the_command_gets_what_this_program_was_started_with() {
    let project = Project::new("ending");
    let mut list = project.list("echo out; exit 7");
    let (file, _) = tell_in_files(&project, &mut list);
    list["at_end"] = at_end(SHOW_START, &["given"]);
    let mut tent = project.tent(&list, USUAL_LIMITS);
    let ended = tent.env("KEPT", "kept").output().unwrap();
    assert_eq!(ended.status.code(), Some(0), "{ended:?}");
    let folder = env::current_dir().unwrap();
    let want = format!(
        "out\ngiven 7 300 kept {}\n{}\n0 1 2 9 ",
        folder.display(),
        project.around.join("list.json").display()
    );
    assert_eq!(String::from_utf8_lossy(&ended.stdout), want);
    let want: Value = serde_json::from_str(OUTCOME_OF_V1_1_0).unwrap();
    assert_eq!(read_json(&file), want);

    let mut list = project.list("echo out");
    list["outcome_file"] = raw(file.as_os_str().as_bytes());
    let mut tent = project.tent(&list, USUAL_LIMITS);
    let full = File::options().write(true).open("/dev/full").unwrap();
    let ended = tent.stdout(full).output().unwrap();
    assert_eq!(ended.status.code(), Some(0));
    assert_eq!(ended.stderr, b"");
    let no_space_left = 28;
    assert_eq!(
        read_json(&file),
        outcome("ended", json!({"exit_code": 0, "number": no_space_left}))
    );
}

#[test]
fn the_first_process_is_known_while_the_program_runs_and_takes_the_tent_with_it() {
    let project = Project::new("first-process");
    let mut list = project.list("echo runs; exec sleep 1000");
    let (outcome_file, file) = tell_in_files(&project, &mut list);
    let mut tent = project
        .tent(&list, USUAL_LIMITS)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let mut output = BufReader::new(tent.stdout.take().unwrap());
    let mut line = String::new();
    output.read_line(&mut line).unwrap();
    assert_eq!(line, "runs\n");

    let told = read_json(&file);
    let process = i32::try_from(told["first_process"].as_i64().unwrap()).unwrap();
    let about = fs::read_to_string(format!("/proc/{process}/stat")).unwrap();
    let start = about.rsplit(") ").next().unwrap().split(' ').nth(19);
    let start: u64 = start.unwrap().parse().unwrap();
    assert_eq!(
        told,
        json!({"first_process": process, "first_process_start": start})
    );

    kill_process(Pid::from_raw(process).unwrap(), Signal::KILL).unwrap();
    let mut rest = String::new();
    output.read_to_string(&mut rest).unwrap();
    assert_eq!(rest, "end 137\n");
    assert!(tent.wait().unwrap().success());
    assert_eq!(
        read_json(&outcome_file),
        outcome("ended", json!({"exit_code": 137}))
    );
}

#[test]
fn a_failure_is_told_by_its_kind_with_the_bytes_as_they_are() {
    let project = Project::new("failures");
    let closed = project.folder.join("closed");
    fs::write(&closed, "").unwrap();
    let nowhere = Path::new(OsStr::from_bytes(b"/nowhere\\\xff"));
    let sockets = project.around.join("sockets");
    fs::create_dir(&sockets).unwrap();
    let refuses = project.stand_in_for_bwrap("refuses", r"printf 'a\\\001\377b\n' >&2; exit 1");
    let covers = project.stand_in_for_bwrap(
        "covers",
        r#"first=$1 number=$2; shift 2
        exec /usr/bin/bwrap "$first" "$number" --tmpfs /run/tenter/sockets "$@""#,
    );
    let cases = [
        (
            json!({"/program": {"name": raw(b"no\xffne"), "path": null, "arguments": []}}),
            outcome("not-found", json!({"name": raw(b"no\xffne")})),
        ),
        (
            json!({"/program": {"name": raw("shut"), "path": raw(closed.as_os_str().as_bytes()), "arguments": []}}),
            outcome("not-started", json!({"name": raw("shut"), "number": 13})),
        ),
        (
            json!({"/bwrap": refuses}),
            outcome("bwrap", json!({"text": raw(b"a\\\x01\xffb")})),
        ),
        (
            json!({"/bwrap": covers, "/socket_folder": raw(sockets.as_os_str().as_bytes())}),
            outcome("misplaced", json!({"path": raw("/run/tenter/sockets")})),
        ),
        (
            json!({"/finished/places": project.places(&[nowhere])}),
            outcome(
                "other",
                json!({"text": raw(
                    b"the place /nowhere\\\xff cannot be opened: No such file or directory (os error 2)"
                )}),
            ),
        ),
    ];
    for (changes, want) in cases {
        let mut list = project.list("echo started");
        let (file, _) = tell_in_files(&project, &mut list);
        for (field, value) in changes.as_object().unwrap() {
            *list.pointer_mut(field).unwrap() = value.clone();
        }
        let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
        assert_eq!(read_json(&file), want);
        assert_eq!(ended.stdout, b"end 125\n", "{want}");
        assert_eq!(ended.stderr, b"", "{want}");
        fs::remove_file(file).unwrap();
    }
}

#[test]
fn a_tent_without_a_program_is_made_checked_and_ended() {
    let project = Project::new("made");
    let mut list = project.list("");
    let (file, _) = tell_in_files(&project, &mut list);
    list["program"] = json!(null);
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    assert_eq!(ended.stdout, b"end 0\n", "{ended:?}");
    assert_eq!(read_json(&file), outcome("made", json!({})));

    // A place that lies nowhere shows that the tent is not only said to be made.
    list["finished"]["places"] = project.places(&[Path::new("/a-place-that-is-not-there")]);
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    assert_eq!(ended.stdout, b"end 125\n", "{ended:?}");
    assert_eq!(read_json(&file)["kind"], "other");
}

#[test]
fn what_cannot_be_told_in_a_file_or_by_the_command_is_written_to_errors() {
    let project = Project::new("untold");
    let missing = project.around.join("missing/file");
    let missing = raw(missing.as_os_str().as_bytes());

    let mut list = project.list("echo started");
    list["first_process_file"] = missing.clone();
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let reason = reason_of(&ended);
    assert!(reason.contains("first process cannot be"), "{reason}");
    assert_eq!(ended.stdout, b"", "the program ran");

    let mut list = project.list("exit 7");
    list["outcome_file"] = missing.clone();
    list["at_end"] = json!({"path": missing, "arguments": []});
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    assert_eq!(ended.status.code(), Some(7));
    assert_eq!(ended.status.signal(), None);
    let errors = String::from_utf8(ended.stderr).unwrap();
    let lines: Vec<&str> = errors.lines().collect();
    assert_eq!(lines.len(), 2, "{errors}");
    assert!(lines[0].contains("how the tent went"), "{errors}");
    assert!(
        lines[1].contains("missing/file cannot be started"),
        "{errors}"
    );
}
