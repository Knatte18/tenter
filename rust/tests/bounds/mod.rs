//! Works out what the policy of a throwaway project opens and closes, as `tenter` outside the tents sees it.

use std::fs;
use std::os::unix::ffi::OsStrExt;

use serde::de::DeserializeOwned;
use serde_json::Value;

use tenter::ask::Bounds;
use tenter::decide::{ListQuestion, Unread, read_list};

use crate::lists::raw;
use crate::tents::Project;

/// Returns the value that a list holds in this form.
pub fn taken<T: DeserializeOwned>(value: Value) -> T {
    serde_json::from_value(value).unwrap()
}

/// Returns what the policy with these lines says about what can be asked for.
/// In them and in `PATH`, `BASE` is the folder around the project.
pub fn bounds_of(project: &Project, lines: &str) -> Bounds {
    let base = project.around.to_str().unwrap();
    let tenter_folder = project.folder.join("_tenter");
    let policy = format!("path: ..\n{}\n", lines.replace("BASE", base));
    fs::write(tenter_folder.join("policy.yaml"), policy).unwrap();
    let full = |path: &str| raw(project.around.join(path).as_os_str().as_bytes());
    let question = ListQuestion {
        tenter_folder: taken(full("project/_tenter")),
        project_folder: taken(full("project")),
        start_folder: taken(full("project")),
        runtime_folder: taken(full("runtime")),
        user: taken(raw("me")),
        only_write: None,
        without: Vec::new(),
        own_programs: Vec::new(),
        systemd_run: None,
        false_key: None,
        with_uncopied: false,
        looser: None,
    };
    let variable = |name: &str| match name {
        "HOME" => Some(format!("{base}/home").into_bytes()),
        "PATH" => Some(format!("{base}/programs/bin").into_bytes()),
        _ => None,
    };
    let read = match read_list(&question, &variable) {
        Ok(read) => read,
        Err(Unread::Refused(reason)) => panic!("{}", String::from_utf8_lossy(&reason.words())),
        Err(Unread::Unready { missing, .. }) => panic!("no copy of {missing:?}"),
    };
    if let Err(refused) = &read.list {
        panic!("{}", String::from_utf8_lossy(&refused.words()));
    }
    Bounds::of_policy(read).unwrap()
}
