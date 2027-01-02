//! The door process of a camp, which runs the commands that a policy and its packs list under `outside`.
//!
//! It takes the calls of the camp's live tents, each through a socket in the folder of the tent,
//! and knows the tent by that socket.
//! It ends when it is asked to and when the camp's folder is gone, and it stops the commands that run then.
//! While nobody calls, it only waits, and looks once a second at whether the camp's folder is there.

use std::collections::HashMap;
use std::ffi::{OsStr, OsString};
use std::fs::File;
use std::io::{self, PipeReader, PipeWriter};
use std::os::fd::AsFd;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::thread::JoinHandle;
use std::time::Duration;

use signal_hook::consts::{SIGHUP, SIGINT, SIGTERM};
use signal_hook::iterator::Signals;

use super::caller::SOCKET_NAME;
use super::doorman::TentDoorman;
use crate::camp::{CampProcess, Camps, HeldCamp, HeldTent, read_agreement};
use crate::daemon::{NotServed, answer, answer_requests, read_variables, take_handed};
use crate::doors::door::doorway::serve::{Ended, Programs, take_calls};
use crate::doors::door::doorway::{Variables, stop_left};
use crate::faults::{EXIT_FAILED, Faults, note_panics};
use crate::finished::OutsideCommand;
use crate::kernel;
use crate::listening::listen;
use crate::refusal::Refusal;

/// The first argument that asks to be the door process of a camp.
/// The full path of the camp's folder follows it, and then that of `.tenter`.
pub const WORD: &str = "door-process";

/// The name of the socket in the camp's folder where the process is asked to serve a tent.
pub(crate) const CAMP_SOCKET: &str = "door-socket";

/// The folder in a camp's folder with a mark for each command that runs.
const MARKS_FOLDER: &str = "outside-commands";

/// How many commands of one tent run at once.
const MOST_COMMANDS: usize = 32;

/// The time between two looks at whether the camp's folder is still there.
const LOOK_PAUSE: Duration = Duration::from_secs(1);

/// Is the door process of the camp with the folder until there is a reason to end, and gives the exit code.
/// A command that is stopped gets `grace` between the signal that asks and the one that kills.
/// The process must have one thread and no open file of its own.
pub(crate) fn run(
    camp_folder: &OsStr,
    records: &OsStr,
    grace: Duration,
) -> Result<ExitCode, Refusal> {
    let (answers, variables) = take_handed()?;
    note_panics();
    let faults = Arc::new(Faults::new(records.into(), CampProcess::Door.name()));
    let camp_folder = Path::new(camp_folder);
    Ok(faults.watch(|| {
        let running = match Running::begin(camp_folder, variables, grace, &faults) {
            Ok(running) => running,
            Err(reason) => {
                let start = b"the door process ended, since it could not start: ".as_slice();
                faults.write(&[start, &reason].concat());
                // When this fails too, nobody is left to tell.
                let _ = answer(&answers, Some(&reason));
                return ExitCode::from(EXIT_FAILED);
            }
        };
        let answered = answer(&answers, None);
        drop(answers);
        let reason = match answered {
            Ok(()) => running.wait_until_gone(&faults),
            Err(_) => Some(b"the tenter up that started it was gone".to_vec()),
        };
        if let Some(reason) = &reason {
            let start = b"the door process ended, since ".as_slice();
            faults.write(&[start, reason].concat());
        }
        running.end();
        ExitCode::from(if reason.is_some() { EXIT_FAILED } else { 0 })
    }))
}

/// Ends the commands that a killed door process of the camp has left running. The process must be gone.
/// Each gets `grace` between the signal that asks and the one that kills.
pub(crate) fn stop_left_commands(camp_folder: &Path, grace: Duration) -> io::Result<()> {
    stop_left(&camp_folder.join(MARKS_FOLDER), grace)
}

/// The tents whose calls are taken, and what each call is judged by.
struct Doors {
    camps: Camps,
    camp_folder: PathBuf,
    faults: Arc<Faults>,
    /// The commands that the user has settled.
    settled: Vec<OutsideCommand>,
    /// The variables of the `tenter up` that started the camp.
    environment: Variables,
    programs: Arc<Programs>,
    /// Hangs up when the process is to end.
    ended: PipeReader,
    /// The thread of each tent, by the name of the tent. There is no map once the process is ending.
    tents: Mutex<Option<HashMap<OsString, JoinHandle<()>>>>,
}

impl Doors {
    fn lock_tents(&self) -> MutexGuard<'_, Option<HashMap<OsString, JoinHandle<()>>>> {
        self.tents.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Takes the calls of the live tents, and writes in the file of faults which tents it cannot do that for.
    fn serve_live_tents(self: &Arc<Self>) -> Result<(), Vec<u8>> {
        let held = self.camps.hold_tents(&self.camp_folder);
        let (tents, failures) = held.map_err(|failure| failure.text())?;
        let mut unserved: Vec<Vec<u8>> = failures.iter().map(|failure| failure.text()).collect();
        for tent in tents {
            if let Err(NotServed::Because(reason)) = self.serve(tent) {
                unserved.push(reason);
            }
        }
        if !unserved.is_empty() {
            let start = b"some live tents cannot run commands outside, and must be started again: ";
            let words = [start.as_slice(), &unserved.join(&b'\n')].concat();
            self.faults.write(&words);
        }
        Ok(())
    }

    /// Takes the calls of the live tent with the name. One whose calls are taken already stays so.
    fn serve_named(self: &Arc<Self>, name: &OsStr) -> Result<(), NotServed> {
        let held = self.camps.hold_tent(&self.camp_folder, name);
        self.serve(held.map_err(|failure| NotServed::Because(failure.text()))?)
    }

    /// Takes the calls of the tent until it ends, when it has commands to call.
    fn serve(self: &Arc<Self>, tent: HeldTent) -> Result<(), NotServed> {
        let mut tents = self.lock_tents();
        let tents = tents.as_mut().ok_or(NotServed::Ending)?;
        if tent.list.outside.is_empty() || tents.contains_key(&tent.name) {
            return Ok(());
        }
        let listener = listen(&tent.socket_folder, SOCKET_NAME).map_err(NotServed::Because)?;
        let name = tent.name.clone();
        let doors = Arc::clone(self);
        let thread = self.faults.spawn(move || {
            let (settled, environment) = (&doors.settled, &doors.environment);
            let doorman = TentDoorman::new(&tent, settled, environment, &doors.programs);
            let ended = Ended {
                tent: tent.maker.as_open_file(),
                door: doors.ended.as_fd(),
            };
            let tell = |words: &str| doors.faults.write(words.as_bytes());
            take_calls(listener, ended, &doorman, MOST_COMMANDS, &tell);
            if let Some(tents) = doors.lock_tents().as_mut() {
                tents.remove(&tent.name);
            }
        });
        let thread = thread.map_err(|error| {
            NotServed::Because(format!("a thread cannot be started: {error}").into_bytes())
        })?;
        tents.insert(name, thread);
        Ok(())
    }
}

/// A door process that takes calls.
struct Running {
    camp: HeldCamp,
    doors: Arc<Doors>,
    /// Gets a message when the process is asked to end.
    asked_to_end: Receiver<()>,
    /// Is closed to have every call ended.
    ends_calls: PipeWriter,
}

impl Running {
    /// Becomes the door process of the camp, stops what a killed one left running, and takes the calls of the live tents.
    fn begin(
        camp_folder: &Path,
        variables: File,
        grace: Duration,
        faults: &Arc<Faults>,
    ) -> Result<Self, Vec<u8>> {
        let failed =
            |what: &'static str| move |error: io::Error| format!("{what}: {error}").into_bytes();
        let mut signals =
            Signals::new([SIGTERM, SIGINT, SIGHUP]).map_err(failed("listen for signals"))?;
        faults
            .tell_lack_of_memory()
            .map_err(failed("listen for an abort"))?;
        let environment =
            read_variables(variables).map_err(failed("read the variables for the commands"))?;
        kernel::keep_exit_statuses().map_err(failed("keep how programs end"))?;
        let camp =
            HeldCamp::hold(camp_folder, CampProcess::Door).map_err(|failure| failure.text())?;
        let agreement = read_agreement(camp_folder).map_err(|failure| failure.text())?;
        let programs = Programs {
            grace,
            marks: camp_folder.join(MARKS_FOLDER),
        };
        programs
            .begin(&|words| faults.write(words.as_bytes()))
            .map_err(failed("make the folder for the marks of commands"))?;
        let (ended, ends_calls) = io::pipe().map_err(failed("open a pipe"))?;
        let doors = Arc::new(Doors {
            // A camp's folder lies in the runtime folder.
            camps: Camps {
                folder: camp_folder.parent().unwrap_or(camp_folder).into(),
            },
            camp_folder: camp_folder.into(),
            faults: Arc::clone(faults),
            settled: agreement.outside,
            environment,
            programs: Arc::new(programs),
            ended,
            tents: Mutex::new(Some(HashMap::new())),
        });
        let (tell, asked_to_end) = mpsc::channel();
        faults
            .spawn(move || {
                for _ in signals.forever() {
                    // Nobody listens for this once the process ends.
                    let _ = tell.send(());
                }
            })
            .map_err(failed("start a thread"))?;
        let listener = listen(camp_folder, CAMP_SOCKET)?;
        let asked = Arc::clone(&doors);
        faults
            .spawn(move || {
                let all = Arc::clone(&asked);
                let serve = Arc::new(move |name: &OsStr| all.serve_named(name));
                answer_requests(&serve, &asked.faults, &listener, &asked.ended);
            })
            .map_err(failed("start a thread"))?;
        doors.serve_live_tents()?;
        Ok(Self {
            camp,
            doors,
            asked_to_end,
            ends_calls,
        })
    }

    /// Waits until the process has a reason to end by itself, and returns it. There is none when it is asked to end.
    fn wait_until_gone(&self, faults: &Faults) -> Option<Vec<u8>> {
        loop {
            match self.asked_to_end.recv_timeout(LOOK_PAUSE) {
                Err(RecvTimeoutError::Timeout) => {}
                _ => return None,
            }
            match self.camp.why_gone() {
                Ok(None) => {}
                Ok(gone) => return gone,
                Err(error) => {
                    let words = format!("the folder of the camp cannot be looked at: {error}");
                    faults.write(words.as_bytes());
                }
            }
        }
    }

    /// Stops every command, and returns when all of them are gone.
    fn end(self) {
        let threads = self.doors.lock_tents().take();
        drop(self.ends_calls);
        for thread in threads.unwrap_or_default().into_values() {
            // A panic in the thread has ended the process.
            let _ = thread.join();
        }
    }
}
