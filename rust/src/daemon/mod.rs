//! The camp daemon, which each camp has in the background for as long as the camp is started.
//!
//! It has the live tents served through sockets in each tent's folder: by the git doorman and the desk that takes
//! what agents ask for, which are parts of it, and by the proxy, a program that it starts and that ends with it.
//! It says when a login is renewed, and has the same program do that in a process that can outlive it.
//! It ends when it is asked to, when the camp's folder is gone, and when the proxy fails.

mod asking;
mod renewals;
mod serving;
mod starting;

use std::ffi::{OsStr, OsString};
use std::fs::File;
use std::io::{self, PipeWriter, Read};
use std::os::fd::RawFd;
use std::path::Path;
use std::process::ExitCode;
use std::sync::mpsc::{self, Receiver, RecvTimeoutError, Sender};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use serde::{Deserialize, Serialize};
use signal_hook::consts::{SIGHUP, SIGINT, SIGTERM};
use signal_hook::iterator::Signals;

use crate::ask::serve::Desk;
use crate::camp::{CampProcess, Camps, HeldCamp};
use crate::doors::door::doorway::Variables;
use crate::doors::git_door::doorman;
use crate::doors::git_door::doorman::serve::GitDoorman;
use crate::faults::{EXIT_FAILED, Faults, note_panics};
use crate::helper::{Helper, Undone, Waits};
use crate::list::{Object, Text};
use crate::listening::listen;
use crate::refusal::Refusal;
use crate::{kernel, limit};
pub(crate) use asking::{
    LATE_AFTER, NotAsked, SOCKET, answer, answer_requests, ask_to_serve, is_answering,
};
use renewals::Renewals;
pub(crate) use serving::NotServed;
use serving::Serving;
pub(crate) use starting::start;

/// The first argument that asks to be the daemon of a camp.
/// The full path of the camp's folder follows it, and then that of `.tenter`.
pub const WORD: &str = "camp-daemon";

/// The number of the open file where the daemon says once whether it serves.
const ANSWERS: RawFd = 3;

/// The number of the open file where the daemon reads the variables that the camp was started with.
const VARIABLES: RawFd = 4;

/// The name of the program that is the proxy, which is also what the user knows it by.
const PROXY_NAME: &str = "tenter-proxy";

/// The time between two looks at whether the camp's folder is still there.
const LOOK_PAUSE: Duration = Duration::from_secs(1);

/// What a camp daemon works with.
pub struct Settings {
    /// How the git doorman works.
    pub doorman: doorman::serve::Settings,
    /// What the command line of the proxy begins with, before the two paths that the daemon got itself.
    /// Without it, that is the program `tenter-proxy` beside the path that this process was started by.
    pub proxy: Option<Vec<OsString>>,
    /// How long the proxy is waited for, and at the end git too.
    pub waits: Waits,
}

/// The variables as the one who starts the daemon hands them over.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Handed {
    /// Each as `NAME=value`.
    environment: Vec<Text>,
}

/// What the daemon hears of while it starts and while it lives.
enum Event {
    AskedToEnd,
    /// The proxy failed, for this reason.
    ProxyFailed(Vec<u8>),
    /// What git left behind under the last daemon is cleared up, or this is why not.
    ClearedUp(Option<Vec<u8>>),
}

/// A camp daemon that serves.
struct Running {
    camp: HeldCamp,
    serving: Arc<Serving>,
    events: Receiver<Event>,
    end_wait: Duration,
    /// Is closed to have no more requests taken.
    ends_requests: PipeWriter,
}

/// Is the daemon of the camp with the folder until there is a reason to end, and gives the exit code of the process.
/// `started_by` is the path this process was started by. The process must have one thread and no open file of its own.
pub(crate) fn run(
    camp_folder: &OsStr,
    records: &OsStr,
    started_by: &OsStr,
    settings: &Settings,
) -> Result<ExitCode, Refusal> {
    let (answers, variables) = take_handed()?;
    kernel::share_one_arena();
    note_panics();
    let faults = Arc::new(Faults::new(records.into(), CampProcess::Daemon.name()));
    let start = Start {
        camp_folder: Path::new(camp_folder),
        records,
        started_by: Path::new(started_by),
        settings,
        faults: &faults,
    };
    Ok(faults.watch(|| start.run(answers, variables)))
}

/// Returns the open files that a process of a camp was started with:
/// where it says once whether it serves, and where the variables come from.
/// It keeps every open file from the programs that this process starts, which must have one thread.
pub(crate) fn take_handed() -> Result<(File, File), Refusal> {
    kernel::keep_open_files()
        .map_err(|error| Refusal::because("the open files cannot be marked", error))?;
    let handed = |number| {
        let file = kernel::take_open_file(number).map(File::from);
        file.map_err(|error| Refusal::because("only tenter up starts this process", error))
    };
    Ok((handed(ANSWERS)?, handed(VARIABLES)?))
}

/// What a daemon is started with.
struct Start<'a> {
    camp_folder: &'a Path,
    records: &'a OsStr,
    started_by: &'a Path,
    settings: &'a Settings,
    faults: &'a Arc<Faults>,
}

impl Start<'_> {
    /// Starts to serve, says so or why not in `answers`, and serves until there is a reason to end.
    fn run(&self, answers: File, variables: File) -> ExitCode {
        let running = match self.begin(variables) {
            Ok(running) => running,
            Err(reason) => {
                let start = b"the camp daemon ended, since it could not start: ".as_slice();
                self.faults.write(&[start, &reason].concat());
                // When this fails too, nobody is left to tell.
                let _ = asking::answer(&answers, Some(&reason));
                return ExitCode::from(EXIT_FAILED);
            }
        };
        let answered = asking::answer(&answers, None);
        drop(answers);
        let reason = match answered {
            Ok(()) => running.wait_until_gone(self.faults),
            Err(_) => Some(b"the tenter up that started it was gone".to_vec()),
        };
        if let Some(reason) = &reason {
            let start = b"the camp daemon ended, since ".as_slice();
            self.faults.write(&[start, reason].concat());
        }
        drop(running.ends_requests);
        running.serving.end(running.end_wait);
        ExitCode::from(if reason.is_some() { EXIT_FAILED } else { 0 })
    }

    /// Becomes the daemon of the camp, and serves its live tents. After an error nothing of it is left running.
    fn begin(&self, variables: File) -> Result<Running, Vec<u8>> {
        let failed =
            |what: &'static str| move |error: io::Error| format!("{what}: {error}").into_bytes();
        let signals =
            Signals::new([SIGTERM, SIGINT, SIGHUP]).map_err(failed("listen for signals"))?;
        self.faults
            .tell_lack_of_memory()
            .map_err(failed("listen for an abort"))?;
        let variables =
            read_variables(variables).map_err(failed("read the variables for the daemon"))?;
        limit::turn_off_core_dumps().map_err(failed("turn off core dumps"))?;
        limit::raise().map_err(failed("raise the limit on open files"))?;
        kernel::keep_exit_statuses().map_err(failed("keep how programs end"))?;
        let camp = HeldCamp::hold(self.camp_folder, CampProcess::Daemon)
            .map_err(|failure| failure.text())?;

        let faults = self.faults;
        let doorman = GitDoorman::new(
            self.camp_folder,
            self.started_by,
            variables,
            &self.settings.doorman,
            faults,
        )?;
        let (tell, events) = mpsc::channel();
        let told = tell.clone();
        let waits = self.settings.waits;
        let started = Helper::start(&self.proxy_command(), camp.lock(), waits, move |reason| {
            // Nobody listens for this once the daemon ends.
            let _ = told.send(Event::ProxyFailed(reason.to_vec()));
        });
        let (proxy, voice) = started.map_err(failed("start its helper tenter-proxy"))?;
        let serving = Arc::new(Serving {
            // A camp's folder lies in the runtime folder.
            camps: Camps {
                folder: self.camp_folder.parent().unwrap_or(self.camp_folder).into(),
            },
            camp_folder: self.camp_folder.into(),
            faults: Arc::clone(faults),
            renewals: Arc::new(Renewals::new(self.camp_folder.into(), Arc::clone(faults))),
            doorman,
            desk: Desk::new(self.records.into(), faults),
            proxy,
            tents: Mutex::new(Some(Default::default())),
        });
        let followed = Arc::clone(&serving);
        faults
            .spawn(move || voice.follow(&followed.proxy, |asked| followed.hear(asked)))
            .map_err(failed("start a thread"))?;
        let begun = begin_serving(&serving, signals, tell, &events, faults);
        match begun {
            Ok(ends_requests) => Ok(Running {
                camp,
                serving,
                events,
                end_wait: waits.end,
                ends_requests,
            }),
            Err(reason) => {
                serving.end(waits.end);
                Err(reason)
            }
        }
    }

    /// Returns the command line of the proxy.
    fn proxy_command(&self) -> Vec<OsString> {
        let beside = || vec![self.started_by.with_file_name(PROXY_NAME).into_os_string()];
        let mut command = self.settings.proxy.clone().unwrap_or_else(beside);
        command.extend([self.camp_folder.into(), self.records.into()]);
        command
    }
}

/// Waits until the doorman and the proxy are ready, and serves the live tents and the requests to serve more.
/// It returns what has the requests end when it is dropped.
fn begin_serving(
    serving: &Arc<Serving>,
    mut signals: Signals,
    tell: Sender<Event>,
    events: &Receiver<Event>,
    faults: &Arc<Faults>,
) -> Result<PipeWriter, Vec<u8>> {
    let failed = |error: io::Error| format!("start a thread: {error}").into_bytes();
    let asked = Arc::clone(serving);
    let tell_asked = tell.clone();
    faults
        .spawn(move || {
            for _ in signals.forever() {
                asked.proxy.call_off();
                // Nobody listens for this once the daemon ends.
                let _ = tell_asked.send(Event::AskedToEnd);
            }
        })
        .map_err(failed)?;
    // The proxy gets ready meanwhile, and the daemon still ends at once when it is asked to.
    let doorman = Arc::clone(&serving.doorman);
    faults
        .spawn(move || {
            let _ = tell.send(Event::ClearedUp(doorman.clear_up_after_the_last()));
        })
        .map_err(failed)?;
    serving.proxy.wait_until_ready().map_err(|undone| {
        let start = b"its helper tenter-proxy is not ready: ".as_slice();
        match undone {
            Undone::CalledOff => b"it was asked to end".to_vec(),
            Undone::Because(reason) => [start, &reason].concat(),
        }
    })?;
    // The sender lives on in the thread for signals.
    match events.recv().unwrap_or(Event::AskedToEnd) {
        Event::ClearedUp(fault) => {
            if let Some(words) = fault {
                faults.write(&words);
            }
        }
        Event::AskedToEnd => return Err(b"it was asked to end".to_vec()),
        Event::ProxyFailed(reason) => return Err(proxy_failed(&reason)),
    }
    let listener = listen(&serving.camp_folder, asking::SOCKET)?;
    serving.serve_live_tents()?;
    let (ended, ends_requests) = io::pipe().map_err(failed)?;
    let all = Arc::clone(serving);
    faults
        .spawn(move || {
            let faults = Arc::clone(&all.faults);
            let serve = Arc::new(move |name: &OsStr| all.serve_named(name));
            asking::answer_requests(&serve, &faults, &listener, &ended);
        })
        .map_err(failed)?;
    Ok(ends_requests)
}

/// Returns the words that say that the proxy failed for the reason.
fn proxy_failed(reason: &[u8]) -> Vec<u8> {
    [b"its helper tenter-proxy failed: ", reason].concat()
}

/// Reads the variables that the camp was started with, each with its name and value.
pub(crate) fn read_variables(mut file: File) -> io::Result<Variables> {
    let mut content = Vec::new();
    file.read_to_end(&mut content)?;
    let Object(Handed { environment }) = serde_json::from_slice(&content)?;
    let pairs = environment.iter().filter_map(|variable| {
        let variable = variable.as_bytes();
        let at = variable.iter().position(|&byte| byte == b'=')?;
        Some((variable[..at].to_vec(), variable[at + 1..].to_vec()))
    });
    Ok(pairs.collect())
}

impl Running {
    /// Waits until the daemon has a reason to end by itself, and returns it. There is none when it is asked to end.
    fn wait_until_gone(&self, faults: &Faults) -> Option<Vec<u8>> {
        let mut last_fault = String::new();
        let mut has_freed = false;
        loop {
            match self.events.recv_timeout(LOOK_PAUSE) {
                Ok(Event::ProxyFailed(reason)) => return Some(proxy_failed(&reason)),
                Ok(Event::ClearedUp(_)) => continue,
                Ok(Event::AskedToEnd) | Err(RecvTimeoutError::Disconnected) => return None,
                Err(RecvTimeoutError::Timeout) => {}
            }
            // The C library keeps what the many threads have freed. A thread frees its last a moment after its work,
            // and giving back in the midst of work would only have the memory fetched again.
            if self.serving.doorman.has_let_go() {
                has_freed = true;
            } else if has_freed {
                has_freed = false;
                kernel::give_back_memory();
            }
            match self.camp.why_gone() {
                Ok(None) => {}
                Ok(gone) => return gone,
                // The same fault would otherwise fill the file with a line for each look.
                Err(error) if error.to_string() != last_fault => {
                    last_fault = error.to_string();
                    let words = format!("the folder of the camp cannot be looked at: {last_fault}");
                    faults.write(words.as_bytes());
                }
                Err(_) => {}
            }
        }
    }
}
