//! Tests when a camp can be stopped and is removed, and that nothing of a camp that goes on is stopped.
//! It also tests who may remove the record of a tent.

mod daemons;
mod lists;
mod tents;

use std::cell::RefCell;
use std::fs::{self, File};
use std::os::fd::{AsFd, IntoRawFd};
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::slice;
use std::thread;
use std::time::Duration;

use rustix::process::{Pid, WaitId, WaitIdOptions, getpid, waitid};
use serde_json::{Value, json};
use tenter::camp::process::start_time;
use tenter::camp::{Camp, CampProcess, Camps, Lock, StopWaits};

use daemons::LiveTent;
use tents::Project;

const CAMP_RECORD: &str = include_str!("kept/record-of-a-camp.json");
const DAEMON_RECORD: &str = include_str!("kept/record-of-a-daemon.json");

/// The path that the camp of the example covers.
const COVERED: &str = "/home/me/Code/webshop";

/// Waits for what does not end within a test that goes well.
const PATIENT: StopWaits = StopWaits {
    asked: Duration::from_secs(20),
    killed: Duration::from_secs(20),
};

/// Makes the folder of a camp with the record of the example in the state, and returns what finds it.
fn make_camp(project: &Project, state: &str) -> (Camps, PathBuf) {
    let folder = project.around.join("camp");
    fs::create_dir(&folder).unwrap();
    let mut record: Value = serde_json::from_str(CAMP_RECORD).unwrap();
    record["state"] = json!(state);
    fs::write(folder.join("camp.json"), record.to_string()).unwrap();
    let camps = Camps {
        folder: project.around.clone(),
    };
    (camps, folder)
}

/// Returns the camp, which must be there.
fn find(camps: &Camps) -> Camp {
    let found = camps.find(Path::new(COVERED)).unwrap();
    found.expect("the camp is there")
}

/// Writes that this process, or an earlier one with its number, is the daemon of the camp, and holds the lock of one.
fn be_daemon(camp_folder: &Path, started: u64) -> File {
    let mut record: Value = serde_json::from_str(DAEMON_RECORD).unwrap();
    record["process_id"] = json!(getpid().as_raw_nonzero().get());
    record["process_start"] = json!(started);
    fs::write(camp_folder.join("program.json"), record.to_string()).unwrap();
    let lock = File::create(camp_folder.join("program.lock")).unwrap();
    lock.lock().unwrap();
    lock
}

/// Reports whether the child of this process with the number still runs.
fn runs(number: i64) -> bool {
    let child = i32::try_from(number).ok().and_then(Pid::from_raw);
    let child = child.expect("a child has a number above 0");
    // The child is left to be waited for by the one who started it.
    let options = WaitIdOptions::EXITED | WaitIdOptions::NOHANG | WaitIdOptions::NOWAIT;
    let ended = waitid(WaitId::Pid(child), options).expect("the process is a child of this one");
    ended.is_none()
}

#[test]
fn a_record_is_taken_over_only_with_its_own_lock() {
    let project = Project::new("taking-over");
    let (camps, camp_folder) = make_camp(&project, "started");
    let make_tent = |name| {
        let folder = camp_folder.join("tents").join(name);
        fs::create_dir_all(&folder).unwrap();
        fs::write(folder.join("list"), "").unwrap();
        let lock = Lock::wait_for(&folder.join("lock")).unwrap();
        (folder, lock)
    };
    let ((own, own_lock), (other, other_lock)) = (make_tent("own"), make_tent("other"));
    // A file that is refused is closed, so each try gets one of its own.
    let open_again = |name| File::open(own.join(name)).unwrap().into_raw_fd();
    let copy_of = |lock: &Lock| lock.as_fd().try_clone_to_owned().unwrap().into_raw_fd();
    let around = own.join("../../../project");
    let forged = [
        ("lock file that is opened again", &own, open_again("lock")),
        ("another file of the tent", &own, open_again("list")),
        ("lock of another tent", &own, copy_of(&other_lock)),
        ("number of no open file", &own, 1 << 20),
        ("folder outside", &project.folder, copy_of(&own_lock)),
        ("folder of the camp", &camp_folder, copy_of(&own_lock)),
        ("folder that leads out", &around, copy_of(&own_lock)),
    ];
    for (name, folder, number) in forged {
        assert!(camps.take_over(folder, number).is_err(), "{name}");
    }
    assert_eq!(camps.live_tents().unwrap().len(), 2);

    let taken = camps.take_over(&own, copy_of(&own_lock)).unwrap();
    taken.remove(&camps).unwrap();
    assert!(!own.exists());
    assert!(other.exists());
}

#[test]
fn a_camp_is_stopped_only_once_its_tents_may_be() {
    let project = Project::new("stopping");
    let (camps, folder) = make_camp(&project, "started");
    let camp = find(&camps);
    let tent = LiveTent::new(&project, "one", &json!({}), Path::new("/usr/bin/git"));
    // The number of the first process was given to this process since, which must live on.
    let own = getpid().as_raw_nonzero().get();
    let first = json!({"first_process": own, "first_process_start": 7});
    fs::write(tent.folder.join("first-process"), first.to_string()).unwrap();
    let ended = folder.join("tents/ended");
    fs::create_dir(&ended).unwrap();
    let daemon = be_daemon(&folder, start_time(getpid()).unwrap());
    let cleared = RefCell::new(Vec::new());
    let clear = |folder: &Path| cleared.borrow_mut().push(folder.to_path_buf());
    let stop_daemon = |waits| camps.stop_process(&camp, CampProcess::Daemon, waits);
    let record = || -> Value {
        serde_json::from_slice(&fs::read(folder.join("camp.json")).unwrap()).unwrap()
    };
    let mut example: Value = serde_json::from_str(CAMP_RECORD).unwrap();

    let unasked = camps.mark_stopping(&camp, |_| false).unwrap();
    assert_eq!(unasked.len(), 1);
    let maker = unasked[0].process_id;
    assert!(!ended.exists());
    assert_eq!(record(), example);
    // The daemon that is written down is this process.
    camps.stop_tents(&camp, PATIENT).unwrap();
    stop_daemon(PATIENT).unwrap();
    camps.remove_stopped(&camp, clear).unwrap();
    assert!(runs(maker));

    drop(daemon);
    fs::remove_file(folder.join("program.json")).unwrap();
    let agreed = camps.mark_stopping(&camp, |tent| tent.process_id == maker);
    assert!(agreed.unwrap().is_empty());
    example["state"] = json!("stopping");
    assert_eq!(record(), example);
    let refused = camps.remove_stopped(&camp, clear).unwrap_err().text();
    assert!(refused.starts_with(&camp.tenter_folder), "{refused:?}");
    assert!(cleared.borrow().is_empty());

    camps.stop_tents(&camp, PATIENT).unwrap();
    assert!(!runs(maker));
    stop_daemon(PATIENT).unwrap();
    // The test holds the lock of the tent.
    drop(tent);
    camps.remove_stopped(&camp, clear).unwrap();
    assert_eq!(cleared.borrow().as_slice(), slice::from_ref(&folder));
    assert!(!folder.exists());
    assert!(camps.find(Path::new(COVERED)).unwrap().is_none());
    camps.remove_stopped(&camp, clear).unwrap();
    assert_eq!(cleared.borrow().len(), 1);
}

#[test]
fn a_stopped_daemon_is_gone_only_with_its_lock() {
    let project = Project::new("stopping-daemon");
    let (camps, folder) = make_camp(&project, "stopping");
    let camp = find(&camps);
    // No process with this number started at this time, so the daemon that is written down is gone.
    let lock = be_daemon(&folder, 1);
    let short = StopWaits {
        asked: Duration::from_millis(100),
        killed: Duration::from_millis(100),
    };
    let stop_daemon = |waits| camps.stop_process(&camp, CampProcess::Daemon, waits);
    let error = stop_daemon(short).unwrap_err().text();
    let text = String::from_utf8_lossy(&error);
    let is_named = error.starts_with(Path::new(COVERED).join("_tenter").as_os_str().as_bytes());
    assert!(is_named && text.contains("program.lock"), "{text}");
    let holder = thread::spawn(move || {
        thread::sleep(Duration::from_millis(100));
        drop(lock);
    });
    stop_daemon(PATIENT).unwrap();
    holder.join().unwrap();
}
