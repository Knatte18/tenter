//! Tests that the door hands a call to code in this process, and what the one who calls hears of it.

mod lists;
mod tents;

use std::fs::File;
use std::io::{self, Write};
use std::os::fd::{AsFd, AsRawFd};
use std::os::unix::net::UnixListener;
use std::path::PathBuf;
use std::sync::mpsc::{self, Sender};
use std::thread;
use std::time::Duration;

use serde_json::{Value, from_value};
use tenter::doorway::call::{Call, Failed};
use tenter::doorway::serve::{CallEnd, Ended, Filter, Rules, Streams, Work, take_calls};

use lists::raw;
use tents::Project;

/// Does the calls `add` and `wait` in this process, and refuses every other one.
struct InProcess {
    /// Is told when the code of a call `wait` runs.
    waits: Sender<()>,
}

impl Filter for InProcess {
    fn judge(&self, call: &Call) -> Result<Work, String> {
        let words: Vec<&[u8]> = call.words.iter().map(|word| word.as_bytes()).collect();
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
fn a_call_is_done_by_code_in_the_process() {
    let project = Project::new("doorway");
    // The path of a socket has a short limit, which the folder of the build can pass.
    // So the socket is made and reached through an open folder.
    let folder = File::open(&project.around).unwrap();
    let socket = PathBuf::from(format!("/proc/self/fd/{}/socket", folder.as_raw_fd()));
    let listener = UnixListener::bind(&socket).unwrap();
    listener.set_nonblocking(true).unwrap();
    let rules = Rules {
        most_calls: 1,
        grace: Duration::from_secs(1),
        marks: project.around.join("marks"),
    };
    rules.begin(&|words| panic!("{words}")).unwrap();
    let (tent, _tent_lives) = io::pipe().unwrap();
    let (door, end_door) = io::pipe().unwrap();
    let call = |words: &[&str]| {
        let words: Value = words.iter().map(raw).collect();
        let call = Call::new(
            from_value(words).unwrap(),
            from_value(raw("/work")).unwrap(),
        );
        call.make(&socket)
    };
    thread::scope(|scope| {
        let ended = Ended {
            tent: tent.as_fd(),
            door: door.as_fd(),
        };
        let faults = |words: &str| panic!("{words}");
        let (waits, has_begun) = mpsc::channel();
        let filter = InProcess { waits };
        let serving = scope.spawn(move || take_calls(&listener, ended, &filter, &rules, &faults));

        assert!(matches!(call(&["add", "2", "3"]), Ok(5)));
        let refused = call(&["remove"]);
        assert!(
            matches!(refused, Err(Failed::Refused(told)) if told == "only add is known in /work")
        );

        let waiting = scope.spawn(|| call(&["wait"]));
        has_begun.recv().unwrap();
        drop(end_door);
        serving.join().unwrap();
        assert!(matches!(waiting.join().unwrap(), Err(Failed::Stopped(_))));
    });
    assert!(matches!(call(&["add", "2", "3"]), Err(Failed::Closed)));
}
