//! Tests how a camp is started and marked while it gets a daemon, when it takes a tent, where tents are tried,
//! who may write in the `.tenter` folder of a project, and the files that are kept there of the last tent.

mod lists;
mod tents;

use std::fs::{self, File};
use std::os::unix::fs::{PermissionsExt, symlink};
use std::path::Path;
use std::process;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread;

use serde_json::{Value, json};
use tenter::camp::{
    Camps, Files, NewTent, NotAdded, NotStarted, Replacement, State, lock_records, read_agreement,
    read_last, replace_last,
};
use tenter::finished::Agreement;

use tents::Project;

const CAMP_RECORD: &str = include_str!("kept/record-of-a-camp.json");
const TENT_RECORD: &str = include_str!("kept/record-of-a-tent.json");
const LIST: &str = include_str!("kept/finished-list.json");

/// The one login that the finished list has, as the user has settled it.
const SETTLED: &str = include_str!("kept/settled-logins.json");

/// The path that the camp of the example covers, and its `_tenter` folder.
const COVERED: &str = "/home/me/Code/webshop";
const TENTER_FOLDER: &str = "/home/me/Code/webshop/_tenter";

/// The name of the folder of the camp of the example, which is worked out from its `_tenter` folder.
const FOLDER_NAME: &str = "0469a0824539";

/// When the camp of the example was started, in seconds since 1970.
const STARTED: i64 = 1_798_189_860;

/// Returns a runtime folder that does not exist yet.
fn no_camps(project: &Project) -> Camps {
    Camps {
        folder: project.around.join("run"),
    }
}

/// Starts the camp of the example, or gives it a new daemon.
fn replace(camps: &Camps, now: i64) -> Replacement {
    match camps.replace(Path::new(TENTER_FOLDER), COVERED.as_bytes(), now) {
        Ok(begun) => begun,
        Err(_) => panic!("the camp can be started"),
    }
}

/// Returns the word for the state of the camp of the example.
fn state(camps: &Camps) -> &'static str {
    let found = camps.find(Path::new(COVERED)).unwrap();
    found.expect("the camp is there").state.word()
}

/// Returns the JSON value that the file holds.
fn read(file: &Path) -> Value {
    serde_json::from_slice(&fs::read(file).unwrap()).unwrap()
}

#[test]
fn a_camp_is_started_once_and_has_crashed_until_it_has_a_daemon() {
    let project = Project::new("starting");
    let camps = no_camps(&project);
    let example: Value = serde_json::from_str(CAMP_RECORD).unwrap();

    let new = replace(&camps, STARTED);
    assert!(new.before.is_none());
    assert_eq!(new.folder, camps.folder.join(FOLDER_NAME));
    let record = new.folder.join("camp.json");
    assert_eq!(read(&record), example);
    assert_eq!(state(&camps), "running");
    drop(new);
    assert_eq!(state(&camps), "crashed");

    let crashed = replace(&camps, STARTED + 1);
    assert!(crashed.before == Some(State::Crashed));
    // Every later start leaves the time as the first one set it.
    assert_eq!(read(&record), example);
    let logins = crashed.folder.join("logins");
    fs::write(&logins, SETTLED).unwrap();
    let settled = read_agreement(&crashed.folder).unwrap();
    for (agreement, want) in [
        (&Agreement::default(), json!([])),
        (&settled, read(&logins)["logins"].clone()),
    ] {
        crashed.settle(agreement).unwrap();
        assert_eq!(read(&logins)["logins"], want);
    }
    assert_eq!(
        read(&logins),
        serde_json::from_str::<Value>(SETTLED).unwrap()
    );

    let daemon = File::create(crashed.folder.join("program.lock")).unwrap();
    let before = thread::scope(|scope| {
        // It can begin only once the mark is gone, and then the camp has its daemon.
        let waiting = scope.spawn(|| replace(&camps, STARTED).before);
        daemon.lock().unwrap();
        drop(crashed);
        waiting.join().unwrap()
    });
    assert!(before == Some(State::Running));

    let start = |tenter_folder: &str, path: &str| {
        camps.replace(Path::new(tenter_folder), path.as_bytes(), STARTED)
    };
    let moved = start(TENTER_FOLDER, "/home/me/Code");
    assert!(matches!(moved, Err(NotStarted::Moved { before, .. }) if before == COVERED.as_bytes()));
    let mut stopping = example;
    stopping["state"] = json!("stopping");
    fs::write(&record, stopping.to_string()).unwrap();
    let refused = start(TENTER_FOLDER, COVERED);
    assert!(matches!(refused, Err(NotStarted::Stopping)));
    let around = start("/home/me/_tenter", "/home/me");
    assert!(
        matches!(around, Err(NotStarted::Overlaps { other_path, .. }) if other_path == COVERED.as_bytes())
    );

    // A camp that is started already needs only its own record, and a new one needs that of every other.
    let (docs, docs_folder) = ("/home/me/Code/docs", "/home/me/Code/docs/_tenter");
    assert!(start(docs_folder, docs).is_ok());
    let mut pathless = stopping.clone();
    pathless.as_object_mut().unwrap().remove("path");
    stopping["version"] = json!(99);
    for unread in ["{", &stopping.to_string(), &pathless.to_string()] {
        fs::write(&record, unread).unwrap();
        assert!(matches!(start(docs_folder, docs), Ok(again) if again.before.is_some()));
        let found = camps.find(Path::new(docs)).unwrap().unwrap();
        assert_eq!(found.path, docs.as_bytes());
        assert!(camps.find(Path::new(COVERED)).is_err());
        let own = start(TENTER_FOLDER, COVERED);
        assert!(matches!(own, Err(NotStarted::Failed(_))));
        let inside = start(
            "/home/me/Code/webshop/src/_tenter",
            "/home/me/Code/webshop/src",
        );
        assert!(matches!(inside, Err(NotStarted::MayOverlap { .. })));
    }

    let no_session = Camps {
        folder: project.around.join("missing/run"),
    };
    let refused = no_session.replace(Path::new(TENTER_FOLDER), COVERED.as_bytes(), STARTED);
    assert!(matches!(refused, Err(NotStarted::NoSession)));
}

#[test]
fn a_running_camp_takes_a_tent_once_its_logins_are_settled() {
    let project = Project::new("adding");
    let camps = no_camps(&project);
    let list = serde_json::from_str(LIST).unwrap();
    let tent = NewTent {
        program: b"claude",
        start_folder: COVERED.as_bytes(),
        started: STARTED,
        bwrap: b"/usr/bin/bwrap",
        git: b"/usr/bin/git",
        maker: b"/usr/local/bin/tenter",
        without: &[serde_json::from_value(lists::raw("dotnet")).unwrap()],
        only_write: &[serde_json::from_value(lists::raw("/home/me/Code/webshop/api")).unwrap()],
        label: b"webshop:review",
    };
    let begun = replace(&camps, STARTED);
    let folder = begun.folder.clone();
    let camp = camps.find(Path::new(COVERED)).unwrap().unwrap();
    let add = || camps.add_tent(&camp, &tent, &list);
    let logins = folder.join("logins");
    let daemon = File::create(folder.join("program.lock")).unwrap();
    daemon.lock().unwrap();
    let added = thread::scope(|scope| {
        // The camp takes the tent only once the mark is gone, and what was settled meanwhile counts.
        let waiting = scope.spawn(add);
        fs::write(&logins, SETTLED).unwrap();
        drop(begun);
        waiting.join().unwrap()
    });
    let Ok(own) = added else {
        panic!("the camp takes the tent");
    };
    let mut record: Value = serde_json::from_str(TENT_RECORD).unwrap();
    record["process_id"] = json!(process::id());
    // Nothing has made the tent, so it has no first process.
    record["first_process"] = json!(0);
    record["first_process_start"] = json!(0);
    assert_eq!(read(&own.folder().join("tent.json")), record);
    let written: Value = serde_json::from_str(LIST).unwrap();
    assert_eq!(read(&own.folder().join("list")), written);
    assert_eq!(camps.live_tents().unwrap().len(), 1);

    fs::write(&logins, "{").unwrap();
    assert!(matches!(add(), Err(NotAdded::SettledUnread(_))));
    fs::remove_file(&logins).unwrap();
    assert!(
        matches!(add(), Err(NotAdded::Unsettled(login)) if login.address.as_bytes() == b"api.example.com:443")
    );
    fs::write(&logins, SETTLED).unwrap();
    drop(daemon);
    assert!(matches!(add(), Err(NotAdded::Crashed)));
    let file = folder.join("camp.json");
    let mut stopping = read(&file);
    stopping["state"] = json!("stopping");
    fs::write(&file, stopping.to_string()).unwrap();
    assert!(matches!(add(), Err(NotAdded::Stopping)));
    fs::remove_file(&file).unwrap();
    assert!(matches!(add(), Err(NotAdded::NoCamp)));
    let own_folder = own.folder().to_path_buf();
    own.remove(&camps).unwrap();
    assert!(!own_folder.exists());
}

#[test]
fn only_one_of_overlapping_camps_starts() {
    let project = Project::new("overlapping");
    let camps = no_camps(&project);
    let paths = ["/", "/code", "/code/a", "/code/a/b", "/code/a/b/c"];
    let started = AtomicUsize::new(0);
    thread::scope(|scope| {
        for path in paths {
            let (camps, started) = (&camps, &started);
            scope.spawn(move || {
                match camps.replace(&Path::new(path).join("_tenter"), path.as_bytes(), STARTED) {
                    Ok(_) => _ = started.fetch_add(1, Ordering::Relaxed),
                    Err(NotStarted::Overlaps { .. }) => {}
                    Err(_) => panic!("{path} is refused for another reason"),
                }
            });
        }
    });
    assert_eq!(started.into_inner(), 1);
}

#[test]
fn folders_of_tried_tents_are_removed_when_nobody_holds_them() {
    let project = Project::new("tried");
    let camps = no_camps(&project);
    let add = |name| match camps.add_tried_tent(name) {
        Ok(tried) => tried,
        Err(_) => panic!("the folder can be made"),
    };
    let first = add("first");
    let left = camps.folder.join("try-left");
    fs::create_dir(&left).unwrap();
    let second = add("second");
    assert!(!left.exists());
    for tried in [first, second] {
        assert!(tried.folder.is_dir());
        camps.remove_tried_tent(tried).unwrap();
    }
    let names = fs::read_dir(&camps.folder).unwrap();
    let names: Vec<_> = names.map(|entry| entry.unwrap().file_name()).collect();
    assert_eq!(names, ["lock"]);
}

#[test]
fn records_have_one_writer_and_follow_no_link() {
    let project = Project::new("records");
    let tenter_folder = project.folder.join("_tenter");
    let inside = AtomicUsize::new(0);
    thread::scope(|scope| {
        for _ in 0..20 {
            scope.spawn(|| {
                let _lock = lock_records(&tenter_folder).unwrap();
                assert_eq!(inside.fetch_add(1, Ordering::SeqCst), 0);
                thread::yield_now();
                inside.fetch_sub(1, Ordering::SeqCst);
            });
        }
    });
    let records = project.folder.join(".tenter");
    let rights = fs::metadata(&records).unwrap().permissions().mode();
    assert_eq!(rights & 0o777, 0o700);
    let ignored = records.join(".gitignore");
    assert_eq!(fs::read(&ignored).unwrap(), b"*\n");
    // What a writer left behind that was cut off is replaced, and what the user wrote stays.
    fs::remove_file(&ignored).unwrap();
    fs::write(records.join(".gitignore.new"), "").unwrap();
    for (before, want) in [(None, "*\n"), (Some("mine\n"), "mine\n")] {
        if let Some(content) = before {
            fs::write(&ignored, content).unwrap();
        }
        lock_records(&tenter_folder).unwrap();
        assert_eq!(fs::read_to_string(&ignored).unwrap(), want);
    }

    let (linked, target) = (project.around.join("linked"), project.around.join("target"));
    fs::create_dir(&linked).unwrap();
    fs::create_dir(&target).unwrap();
    symlink(&target, linked.join(".tenter")).unwrap();
    assert!(lock_records(&linked.join("_tenter")).is_err());
    assert_eq!(fs::read_dir(&target).unwrap().count(), 0);
}

/// Returns files with these names and contents.
fn files(pairs: &[(&str, &[u8])]) -> Files {
    let pairs = pairs.iter();
    pairs
        .map(|(name, content)| (name.as_bytes().to_vec(), content.to_vec()))
        .collect()
}

#[test]
fn the_files_of_the_last_tent_are_there_whatever_cuts_the_replacing_off() {
    let project = Project::new("last");
    let records = &project.folder;
    assert_eq!(read_last(records).unwrap(), None);
    let newest = files(&[("policy.yaml", b"c")]);
    for want in [
        files(&[
            ("policy.yaml", b"a\xff"),
            ("packs/go.yaml", b"b"),
            ("files/deep/x", b""),
        ]),
        newest.clone(),
    ] {
        replace_last(records, &want).unwrap();
        assert_eq!(read_last(records).unwrap(), Some(want));
    }
    // This is what is left when the replacing stops between its two moves.
    fs::rename(records.join("last"), records.join("last.old")).unwrap();
    assert_eq!(read_last(records).unwrap(), Some(newest));
}
