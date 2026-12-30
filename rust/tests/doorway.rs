//! Tests that the door hands a call to code in this process or to a program, and what the one who calls hears of it.

mod lists;
mod tents;

use std::fs::{self, File};
use std::io::{self, Write};
use std::os::fd::{AsFd, AsRawFd};
use std::os::unix::net::UnixListener;
use std::path::PathBuf;
use std::process::{Child, Command};
use std::sync::Arc;
use std::sync::mpsc::{self, Sender};
use std::thread;
use std::time::Duration;

use serde_json::{Value, from_value};
use tenter::doors::door::calling::{Call, Failed, Input};
use tenter::doors::door::doorway::serve::{
    CallEnd, Doorman, Ended, Programs, Streams, Work, take_calls,
};

use lists::raw;
use tents::Project;

/// More processes than the times that a short call reads something.
const CROWD: usize = 300;

/// Does the calls `add` and `wait` in this process, has a shell do the call `sh`, and refuses every other one.
struct Known {
    /// Is told when the code of a call `wait` runs.
    waits: Sender<()>,
    programs: Arc<Programs>,
    /// The folder that the shell starts in.
    folder: PathBuf,
}

/// Returns how many times this process has read something, with its threads and the children it has waited for.
fn reads() -> usize {
    let told = fs::read_to_string("/proc/self/io").unwrap();
    let count = told.lines().find_map(|line| line.strip_prefix("syscr: "));
    count.unwrap().parse().unwrap()
}

/// Starts a process that only sleeps, and that is killed when this thread ends.
fn sleeper() -> Child {
    let mut command = Command::new("setpriv");
    command.args(["--pdeathsig", "KILL", "sleep", "600"]);
    command.spawn().unwrap()
}

impl Doorman for Known {
    fn judge(&self, call: &Call) -> Result<Work, String> {
        let words: Vec<&[u8]> = call.words.iter().map(|word| word.as_bytes()).collect();
        if let [b"sh", script] = words.as_slice() {
            let mut command = Command::new("sh");
            command.arg("-c").arg(str::from_utf8(script).unwrap());
            return Ok(Work::Program {
                command,
                folder: File::open(&self.folder).unwrap().into(),
                programs: Arc::clone(&self.programs),
            });
        }
        if words == [b"wait"] {
            let waits = self.waits.clone();
            return Ok(Work::Code(Box::new(move |_, end: CallEnd| {
                waits.send(()).unwrap();
                u8::from(!end.has_come_within(Duration::from_secs(60)).unwrap())
            })));
        }
        let [b"add", one, other] = words.as_slice() else {
            let folder = String::from_utf8_lossy(call.folder.as_bytes());
            return Err(format!("only add is known in {folder}"));
        };
        let sum = one[0] - b'0' + other[0] - b'0';
        Ok(Work::Code(Box::new(move |streams: Streams, _: CallEnd| {
            let mut output = streams.output;
            writeln!(output, "{sum}").map_or(1, |()| sum)
        })))
    }
}

#[test]
fn a_call_is_done_by_code_in_the_process_or_by_a_program() {
    let project = Project::new("doorway");
    // The path of a socket has a short limit, which the folder of the build can pass.
    // So the socket is made and reached through an open folder.
    let folder = File::open(&project.around).unwrap();
    let socket = PathBuf::from(format!("/proc/self/fd/{}/socket", folder.as_raw_fd()));
    let listener = UnixListener::bind(&socket).unwrap();
    listener.set_nonblocking(true).unwrap();
    let (tent, _tent_lives) = io::pipe().unwrap();
    let (door, end_door) = io::pipe().unwrap();
    let call = |words: &[&str]| {
        let words: Value = words.iter().map(raw).collect();
        let call = Call::new(
            from_value(words).unwrap(),
            from_value(raw("/work")).unwrap(),
        );
        call.make(&socket, Input::Nothing)
    };
    let programs = Programs {
        grace: Duration::from_secs(60),
        marks: project.around.join("marks"),
    };
    programs.begin(&|words| panic!("{words}")).unwrap();
    thread::scope(|scope| {
        let ended = Ended {
            tent: tent.as_fd(),
            door: door.as_fd(),
        };
        let faults = |words: &str| panic!("{words}");
        let (waits, has_begun) = mpsc::channel();
        let doorman = Known {
            waits,
            programs: Arc::new(programs),
            folder: project.folder.clone(),
        };
        let serving = scope.spawn(move || take_calls(listener, ended, &doorman, 2, &faults));
        // This call holds one of the two places until the door ends,
        // so each later call is taken only when the one before it gave its place back before its answer.
        let waiting = scope.spawn(|| call(&["wait"]));
        has_begun.recv().unwrap();

        assert!(matches!(call(&["add", "2", "3"]), Ok(5)));
        let refused = call(&["remove"]);
        assert!(
            matches!(refused, Err(Failed::Refused(told)) if told == "only add is known in /work")
        );

        let mut crowd: Vec<Child> = (0..CROWD).map(|_| sleeper()).collect();
        let before = reads();
        assert!(matches!(call(&["sh", "exit 3"]), Ok(3)));
        let count = reads() - before;
        assert!(
            count < CROWD,
            "beside {CROWD} processes, a call read {count} times"
        );
        for sleeper in &mut crowd {
            sleeper.kill().unwrap();
            sleeper.wait().unwrap();
        }
        // A place that is given back late is free for most calls that follow at once, but not for every one.
        for _ in 0..500 {
            assert!(matches!(call(&["sh", "exit 3"]), Ok(3)));
        }

        assert!(matches!(call(&["sh", "sleep 600 & echo $! > left"]), Ok(0)));

        drop(end_door);
        serving.join().unwrap();
        let left = fs::read_to_string(project.folder.join("left")).unwrap();
        let state = fs::read_to_string(format!("/proc/{}/stat", left.trim()));
        let still_runs = state.as_ref().is_ok_and(|state| !state.contains(") Z "));
        if still_runs {
            let mut kill = Command::new("kill");
            kill.args(["-KILL", left.trim()]).status().unwrap();
        }
        assert!(
            !still_runs,
            "what the program left in its group still runs: {state:?}"
        );
        assert!(matches!(waiting.join().unwrap(), Err(Failed::Stopped(_))));
    });
    assert!(matches!(call(&["add", "2", "3"]), Err(Failed::Closed)));
}
