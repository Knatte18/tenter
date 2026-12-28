//! Makes tents of throwaway folders, and leaves no `tenter-tent` behind, also when the test run is killed.

use std::env;
use std::fs;
use std::io::ErrorKind;
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::process::Command;

use rustix::process::{Pid, PidfdFlags, pidfd_open};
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
        let mut places = vec![
            (PathBuf::from("/usr"), place("/usr", "read")),
            (
                self.folder.clone(),
                place(self.folder.as_os_str().as_bytes(), "write"),
            ),
        ];
        for path in readable {
            places.push((path.into(), place(path.as_os_str().as_bytes(), "read")));
        }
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

    /// Returns a command to which another one is added, and which starts that with `list.json` open as number 9.
    pub fn with_an_open_file(&self) -> Command {
        let mut command = Command::new("sh");
        command
            .args(["-c", WITH_AN_OPEN_FILE])
            .arg(self.around.join("list.json"));
        command
    }

    /// Returns every process outside this one that has the path of the folder around the project in its arguments.
    pub fn processes(&self) -> Vec<OwnedFd> {
        let wanted = self.around.as_os_str().as_bytes();
        let entries = fs::read_dir("/proc").expect("/proc can be read");
        entries
            .filter_map(|entry| {
                let folder = entry.ok()?.path();
                let number = folder.file_name()?.to_str()?.parse().ok()?;
                // The process is held before it is looked at, so that another one cannot get its number.
                let held = pidfd_open(Pid::from_raw(number)?, PidfdFlags::empty()).ok()?;
                let arguments = fs::read(folder.join("cmdline")).ok()?;
                let is_wanted = arguments
                    .windows(wanted.len())
                    .any(|window| window == wanted);
                is_wanted.then_some(held)
            })
            .collect()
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

/// Returns the full path of the program that the tests lie in, which needs no library to run.
pub fn own_program() -> PathBuf {
    let path = env::current_exe().expect("the program has a path");
    path.canonicalize().expect("the program is there")
}
