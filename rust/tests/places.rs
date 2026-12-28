//! Makes real tents with every kind of place, and changes what lies outside while a tent is made.

mod lists;
mod tents;

use std::env;
use std::fs::{self, File};
use std::os::fd::AsRawFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::process::{self, Command};

use rustix::io::Errno;
use serde_json::{Value, json};

use lists::{place, raw};
use tents::{PART, Project, USUAL_LIMITS, own_program, reason_of, run_test_in_tent};

/// Returns a place of the kind, with its path.
fn at(path: PathBuf, kind: &str) -> (PathBuf, Value) {
    let value = place(path.as_os_str().as_bytes(), kind);
    (path, value)
}

/// Has the tent of the list made by a `bwrap` that first runs the script in the project.
/// Everything that is mounted has been opened by then.
fn run_before_bwrap(project: &Project, list: &mut Value, script: &str) {
    let folder = project.folder.display();
    let script = format!("set -e\ncd '{folder}'\n{script}\nexec /usr/bin/bwrap \"$@\"");
    list["bwrap"] = project.stand_in_for_bwrap("bwrap", &script);
}

/// Listens on a new socket at the relative path `below` the folder, which must stay open for as long as a tent is made.
/// The kernel lists the socket by a path that ends in `below`.
fn listen_in_open(folder: &File, below: &Path) -> UnixListener {
    // A socket has a short limit on its path, and tenter-tent must be able to look up the one that the kernel lists.
    let open = format!("/proc/{}/fd/{}", process::id(), folder.as_raw_fd());
    UnixListener::bind(Path::new(&open).join(below)).unwrap()
}

#[test]
fn every_kind_of_place_behaves_in_the_tent() {
    let project = Project::new("places-kinds");
    let inside = |name: &str| project.folder.join(name);
    fs::write(inside("readfile"), "read-me").unwrap();
    fs::write(inside("lockfile"), "lock-me").unwrap();
    fs::write(inside("secret"), "secret-bytes").unwrap();
    fs::create_dir(inside("hollow")).unwrap();
    fs::write(inside("hollow/inside"), "hidden").unwrap();
    fs::create_dir_all(inside("outer/inner")).unwrap();
    fs::write(inside("outer/inner/kept"), "kept").unwrap();
    fs::write(inside("conf"), "real-conf").unwrap();

    let script = r#"
printf 'read=%s\n' "$(cat readfile)"
printf 'locked=%s\n' "$(cat lockfile)"
printf 'made=%s\n' "$(cat /tmp/made)"
printf 'conf=%s\n' "$(cat conf)"
printf 'hollow=[%s]\n' "$(ls -A hollow)"
printf 'secret=[%s]\n' "$(cat secret 2>/dev/null)"
(echo changed >lockfile) 2>/dev/null || printf 'lock=ok\n'
echo wrote >outer/inner/written && printf 'write=ok\n'
mv outer moved 2>/dev/null || printf 'held=ok\n'
echo spare >spare && mv spare conf 2>/dev/null || printf 'replace=ok\n'
"#;
    let mut list = project.list(script);
    let put_in = json!({
        "path": raw("/tmp/made"), "kind": "put-in", "target": null, "content": raw("made-content"),
    });
    let conf = json!({
        "path": raw(inside("conf").as_os_str().as_bytes()), "kind": "put-in", "target": null,
        "content": raw("copy-conf"),
    });
    list["places"] = project.places_with([
        at(inside("readfile"), "read"),
        at(inside("lockfile"), "locked"),
        at(inside("secret"), "closed-file"),
        at(inside("hollow"), "empty-folder"),
        at(inside("outer/inner/kept"), "read"),
        ("/tmp/made".into(), put_in),
        (inside("conf"), conf),
    ]);

    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let errors = String::from_utf8_lossy(&ended.stderr);
    assert_eq!(ended.status.code(), Some(0), "{errors}");
    // The put-in and the closed and empty places show a copy or nothing, never what lies on the real disk.
    let want = "read=read-me\nlocked=lock-me\nmade=made-content\nconf=copy-conf\nhollow=[]\nsecret=[]\n\
                lock=ok\nwrite=ok\nheld=ok\nreplace=ok\n";
    assert_eq!(String::from_utf8_lossy(&ended.stdout), want, "{errors}");
    let written = fs::read_to_string(inside("outer/inner/written")).unwrap();
    assert_eq!(written, "wrote\n");
    // The real file behind the put-in keeps its content when the attacker moves another file onto the copy.
    assert_eq!(fs::read_to_string(inside("conf")).unwrap(), "real-conf");

    // The same attacks work in a tent that locks and holds nothing.
    // This run comes last, since it changes what the first one reads.
    let list = project
        .list("echo changed >lockfile && mv outer moved && echo spare >spare && mv spare conf");
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let errors = String::from_utf8_lossy(&ended.stderr);
    assert_eq!(ended.status.code(), Some(0), "{errors}");
    assert_eq!(fs::read_to_string(inside("lockfile")).unwrap(), "changed\n");
    assert!(inside("moved/inner/kept").exists());
    assert_eq!(fs::read_to_string(inside("conf")).unwrap(), "spare\n");
}

/// The folders of the project with a socket in each, and whether a tent opens that.
/// The kernel's list of sockets shows the name of the third one as the start of an entry.
const SOCKETS: [(&str, bool); 6] = [
    ("", false),
    ("readable", false),
    (
        "readable/a\n0: 00000000 00000000 00000000 0000 00 1 ",
        false,
    ),
    ("opened", true),
    ("opened/inner", true),
    ("opened/writable", false),
];

/// Connects to each of the sockets, and writes the number of the error that it gets, or 0.
fn reach_sockets() {
    for (folder, _) in SOCKETS {
        let reached = UnixStream::connect(Path::new(folder).join("s"));
        let number = reached.map_or_else(|error| error.raw_os_error().unwrap(), |_| 0);
        println!("{folder:?}: {number}");
    }
}

#[test]
fn a_socket_outside_answers_only_in_a_sockets_place() {
    if env::var_os(PART).is_some() {
        return reach_sockets();
    }
    let project = Project::new("places-sockets");
    for (name, _) in SOCKETS {
        fs::create_dir_all(project.folder.join(name)).unwrap();
    }
    // Each socket is bound through the project, so that the path the kernel lists holds the name of its folder.
    let folder = File::open(&project.folder).unwrap();
    let listening = SOCKETS.map(|(name, is_open)| {
        let listener = listen_in_open(&folder, &Path::new(name).join("s"));
        listener.set_nonblocking(true).unwrap();
        (name, is_open, listener)
    });
    let mut list = project.list("");
    list["places"] = project.places_with([
        at(project.folder.join("readable"), "read"),
        at(project.folder.join("opened"), "sockets"),
        at(project.folder.join("opened/writable"), "write"),
        at(own_program(), "read"),
    ]);
    let test = "a_socket_outside_answers_only_in_a_sockets_place";
    run_test_in_tent(&mut list, test, "reach");

    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let said = String::from_utf8_lossy(&ended.stdout);
    for (name, is_open, listener) in &listening {
        // Landlock alone would give another error than the cover does.
        let number = if *is_open {
            0
        } else {
            Errno::CONNREFUSED.raw_os_error()
        };
        assert!(
            said.contains(&format!("{name:?}: {number}\n")),
            "{name:?}: {ended:?}"
        );
        assert_eq!(listener.accept().is_ok(), *is_open, "{name:?}");
    }

    let outside = Command::new(own_program())
        .args([test, "--exact", "--nocapture"])
        .env(PART, "reach")
        .current_dir(&project.folder)
        .output()
        .unwrap();
    for (name, _, listener) in &listening {
        assert!(listener.accept().is_ok(), "{name:?}: {outside:?}");
    }
}

#[test]
fn a_socket_that_goes_away_while_the_tent_is_made_does_not_stop_it() {
    let project = Project::new("places-gone");
    let readable = project.folder.join("readable");
    fs::create_dir(&readable).unwrap();
    let folder = File::open(&readable).unwrap();
    let _listener = listen_in_open(&folder, Path::new("s"));
    let mut list = project.list("echo started");
    list["places"] = project.places(&[&readable]);
    run_before_bwrap(
        &project,
        &mut list,
        "echo again >>../starts; rm -f readable/s",
    );

    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    assert_eq!(ended.stdout, b"started\n", "{ended:?}");
    // The first bwrap finds nothing to cover, and cannot make a file for it in a folder that is only read.
    let starts = fs::read_to_string(project.around.join("starts")).unwrap();
    assert_eq!(starts, "again\nagain\n");
}

#[test]
fn a_folder_swapped_for_a_link_while_the_tent_is_made_stops_the_start() {
    let project = Project::new("places-swap");
    let shut = project.folder.join("shut");
    fs::create_dir(&shut).unwrap();
    // The swapped link leads into this folder, so bwrap still makes the tent and the check of the mounts catches it.
    fs::create_dir(project.folder.join("elsewhere")).unwrap();
    let mut list = project.list("echo started");
    list["places"] = project.places_with([at(shut.clone(), "closed-folder")]);

    let plain = project.tent(&list, USUAL_LIMITS).output().unwrap();
    assert_eq!(plain.stdout, b"started\n", "{plain:?}");

    run_before_bwrap(&project, &mut list, "mv shut gone; ln -s elsewhere shut");
    let swapped = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let reason = reason_of(&swapped);
    let want = format!("the mount of {}", shut.display());
    assert!(reason.starts_with(&want), "{reason}");
    assert_eq!(swapped.stdout, b"", "the program ran");
}

#[test]
fn a_mount_of_tenters_own_that_lands_wrong_stops_the_start() {
    let project = Project::new("places-own");
    let sockets = project.around.join("sockets");
    fs::create_dir(&sockets).unwrap();
    let git = fs::canonicalize("/usr/bin/git").expect("the machine has git");
    let git = git.to_str().unwrap();
    let mut list = project.list("echo started");
    list["socket_folder"] = raw(sockets.as_os_str().as_bytes());
    list["git"] = raw(git);
    let plain = project.tent(&list, USUAL_LIMITS).output().unwrap();
    assert_eq!(plain.stdout, b"started\n", "{plain:?}");

    let cases = [
        ("/run/tenter/sockets", "--tmpfs".to_owned()),
        ("/run/tenter/git", "--ro-bind /usr/bin/env".to_owned()),
        (git, "--ro-bind /usr/bin/env".to_owned()),
    ];
    for (number, (path, over)) in cases.into_iter().enumerate() {
        // The stand-in has bwrap mount something else over the right mount.
        let script = format!(
            "first=$1 number=$2; shift 2\nexec /usr/bin/bwrap \"$first\" \"$number\" {over} '{path}' \"$@\""
        );
        list["bwrap"] = project.stand_in_for_bwrap(&format!("bwrap-{number}"), &script);
        let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
        let want = format!("the mount of {path} did not land where it should\n");
        assert_eq!(reason_of(&ended), want);
        assert_eq!(ended.stdout, b"", "the program ran");
    }
}
