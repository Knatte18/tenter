//! Makes tents of throwaway folders, and leaves no `tenter-tent` behind, also when the test run is killed.

// Each test file is built as a program of its own, and each uses a different part of these helpers.
#![allow(dead_code)]

use std::env;
use std::fs;
use std::io::{ErrorKind, Write};
use std::os::fd::AsRawFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{PermissionsExt, symlink};
use std::os::unix::net::UnixListener;
use std::path::{Path, PathBuf};
use std::process::{self, Child, Command, Output, Stdio};

use serde_json::{Value, json};

use crate::lists::{link, place, raw, right_list};

/// The program that makes the tents.
pub const TENTER_TENT: &str = env!("CARGO_BIN_EXE_tenter-tent");

/// The system call filter that every tent runs under, which a test in Go compares with the one that Go makes.
const FILTER: &str = include_str!("../../../internal/handover/testdata/filter.base64");

/// The soft and the hard limit on open files that `tenter-tent` is started with, unless a test needs others.
pub const USUAL_LIMITS: &str = "300:4096";

/// The variable that says what a test does when it runs as a program of its own.
pub const PART: &str = "PART";

/// A shell script that opens the file in its first argument as number 9, and becomes the command in the others.
const WITH_AN_OPEN_FILE: &str = r#"exec 9<"$0"; exec "$@""#;

/// A folder with a project in it, both of which are gone when this is dropped.
pub struct Project {
    /// The folder around the project, which no tent opens by itself. Its path holds no link.
    pub around: PathBuf,
    /// The project, which is empty at first.
    pub folder: PathBuf,
}

impl Project {
    /// Makes the folders. No two tests may give the same name.
    pub fn new(name: &str) -> Self {
        let around = Path::new(env!("CARGO_TARGET_TMPDIR")).join(name);
        match fs::remove_dir_all(&around) {
            Err(error) if error.kind() != ErrorKind::NotFound => panic!("{error}"),
            _ => {}
        }
        fs::create_dir_all(around.join("project")).expect("the folders can be made");
        let around = around.canonicalize().expect("the folder was just made");
        let folder = around.join("project");
        Self { around, folder }
    }

    /// Returns the list of a tent that can write in the project and read `/usr`, and that runs a shell script there.
    pub fn list(&self, script: &str) -> Value {
        let mut list = right_list();
        list["filter"] = json!(FILTER.trim_end());
        list["places"] = self.places(&[]);
        list["start_folder"] = raw(self.folder.as_os_str().as_bytes());
        list["program"] =
            json!({"name": raw("sh"), "path": null, "arguments": [raw("-c"), raw(script)]});
        list
    }

    /// Returns the places of `list`, and those that can only be read.
    pub fn places(&self, readable: &[&Path]) -> Value {
        self.places_with(readable.iter().map(|path| {
            let place = place(path.as_os_str().as_bytes(), "read");
            (path.to_path_buf(), place)
        }))
    }

    /// Returns the places of `list`, and the others, each of which comes with its path.
    pub fn places_with(&self, others: impl IntoIterator<Item = (PathBuf, Value)>) -> Value {
        let mut places = vec![
            (PathBuf::from("/usr"), place("/usr", "read")),
            (
                self.folder.clone(),
                place(self.folder.as_os_str().as_bytes(), "write"),
            ),
        ];
        places.extend(others);
        for path in ["/bin", "/lib", "/lib64", "/sbin"] {
            if let Ok(target) = fs::read_link(path) {
                places.push((path.into(), link(path, target.as_os_str().as_bytes())));
            }
        }
        // Paths are compared part by part.
        places.sort_by(|(one, _), (other, _)| one.cmp(other));
        places.into_iter().map(|(_, place)| place).collect()
    }

    /// Returns the command that makes the tent of the list, with the limits on open files given.
    /// It is killed when the thread that starts it ends.
    pub fn tent(&self, list: &Value, limits: &str) -> Command {
        let file = self.around.join("list.json");
        fs::write(&file, list.to_string()).expect("the list can be written");
        let mut command = self.with_an_open_file();
        command
            // A signal that is ignored outside must not hide the exit code.
            .args(["env", "--ignore-signal=CHLD"])
            .args(["prlimit", &format!("--nofile={limits}")])
            .args(["setpriv", "--pdeathsig", "KILL"])
            .args([TENTER_TENT, "make"])
            .arg(file);
        command
    }

    /// Has the `tenter-tent` at `program` make a tent that writes "started", and returns how it ended.
    /// It calls `meanwhile` while `tenter-tent` runs and waits for its list.
    pub fn tent_with_a_late_list(&self, program: &Path, meanwhile: impl FnOnce(&Child)) -> Output {
        let list = self.around.join("pipe");
        let made = Command::new("mkfifo").arg(&list).status();
        assert!(made.expect("mkfifo starts").success());
        let tent = Command::new("setpriv")
            .args(["--pdeathsig", "KILL"])
            .arg(program)
            .arg("make")
            .arg(&list)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .expect("setpriv starts");
        // The pipe opens only once the program opens it too.
        let mut pipe = fs::File::options()
            .write(true)
            .open(&list)
            .expect("the pipe opens");
        meanwhile(&tent);
        let content = self.list("echo started").to_string();
        pipe.write_all(content.as_bytes())
            .expect("the program reads the list");
        drop(pipe);
        fs::remove_file(&list).expect("the pipe can be removed");
        tent.wait_with_output().expect("the program ends")
    }

    /// Makes a shell script that stands in for `bwrap`, and returns its path as a list holds it.
    /// It gets the arguments of `bwrap`. No two scripts of a project may have the same name.
    pub fn stand_in_for_bwrap(&self, name: &str, script: &str) -> Value {
        let file = self.around.join(name);
        fs::write(&file, format!("#!/bin/sh\n{script}\n")).expect("the script can be written");
        fs::set_permissions(&file, fs::Permissions::from_mode(0o755))
            .expect("the script can be made a program");
        raw(file.as_os_str().as_bytes())
    }

    /// Returns a command to which another one is added, and which starts that with `list.json` open as number 9.
    pub fn with_an_open_file(&self) -> Command {
        let mut command = Command::new("sh");
        command
            .args(["-c", WITH_AN_OPEN_FILE])
            .arg(self.around.join("list.json"));
        command
    }
}

impl Drop for Project {
    fn drop(&mut self) {
        let removed = fs::remove_dir_all(&self.around);
        // A second panic would hide the first.
        if !std::thread::panicking() {
            removed.expect("the folders can be removed");
        }
    }
}

/// Changes the list so that this program runs one of its tests in the tent, as the part given.
/// The program must be open there.
pub fn run_test_in_tent(list: &mut Value, test: &str, part: &str) {
    let path = own_program();
    let path = path.as_os_str().as_bytes();
    let arguments = json!([raw(test), raw("--exact"), raw("--nocapture")]);
    list["program"] = json!({"name": raw(path), "path": raw(path), "arguments": arguments});
    list["environment"] = json!([{"name": raw(PART), "value": raw(part)}]);
}

/// Returns the reason why no tent was made or no program started, as `ended` tells it.
pub fn reason_of(ended: &Output) -> String {
    let written = String::from_utf8(ended.stderr.clone()).expect("the program writes only ASCII");
    assert_eq!(ended.status.code(), Some(125), "{written}");
    let reason = written.strip_prefix("tenter: error: ");
    reason.expect("tenter-tent says who refuses").to_owned()
}

/// A link to a folder, with a path short enough for the sockets in the folder. It is gone when this is dropped.
///
/// The kernel lists a socket under the path that it was made by.
/// Through this link that path leads to the socket for every process, for as long as the link is there.
pub struct ShortLink(PathBuf);

impl ShortLink {
    /// Makes the link. Each process can have one at a time.
    pub fn to(folder: &Path) -> Self {
        let link = env::temp_dir().join(format!("tenter-{}", process::id()));
        match fs::remove_file(&link) {
            Err(error) if error.kind() != ErrorKind::NotFound => panic!("{error}"),
            _ => {}
        }
        symlink(folder, &link).expect("the link can be made");
        Self(link)
    }

    /// Listens on a new socket at `path`, which is seen from the folder.
    pub fn listen_at(&self, path: &str) -> UnixListener {
        UnixListener::bind(self.0.join(path)).expect("the socket can be made")
    }
}

impl Drop for ShortLink {
    fn drop(&mut self) {
        // What is left when this fails is a link that leads nowhere.
        let _ = fs::remove_file(&self.0);
    }
}

/// Listens on a new socket with the name `name` in the folder.
/// Other processes find it there, but the path that the kernel lists for it leads nowhere for them.
pub fn listen_in(folder: &Path, name: &str) -> UnixListener {
    // The path of a socket has a short limit, which the folder of the build can pass.
    // So the socket is made through an open folder.
    let opened = fs::File::open(folder).expect("the folder opens");
    let short = format!("/proc/self/fd/{}/{name}", opened.as_raw_fd());
    UnixListener::bind(short).expect("the socket can be made")
}

/// Returns the full path of the program that the tests lie in, which needs no library to run.
pub fn own_program() -> PathBuf {
    let path = env::current_exe().expect("the program has a path");
    path.canonicalize().expect("the program is there")
}
