//! Serves the tents of one camp as a part of its daemon: it is the git doorman behind a door of each tent,
//! and does what the calls ask for until the tent has ended or the doorman is stopped.

use std::collections::HashMap;
use std::io::{self, PipeWriter};
use std::os::fd::AsFd;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{self, Receiver};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::thread::JoinHandle;
use std::time::{Duration, Instant};

use super::clear_killed_by;
use super::commands::{self, carry_out};
use super::judge::find_checkout;
use super::reach::TentPlaces;
use super::request::{Taken, read_request};
use super::rooms::{Done, Report};
use crate::camp::process::HeldProcess;
use crate::doors::door::calling::Call;
use crate::doors::door::doorway::Variables;
use crate::doors::door::doorway::serve::{Doorman, Ended, Streams, Work, take_calls};
use crate::doors::door::turns::Turns;
use crate::doors::door::waiting::{Ends, Input, wait};
use crate::doors::git_door::shim::request::SOCKET_NAME;
use crate::doors::git_door::table;
use crate::escape;
use crate::faults::{Faults, failure};
use crate::finished::List;
use crate::listening::listen;

/// How many commands a tent may have at once, those that wait for their turn included.
const MOST_WAITING: usize = 16;

/// How many commands run at once for the whole camp.
const MOST_RUNNING: usize = 64;

/// The exit code of a command that the doorman refused. Git itself ends with it when it gives up.
const EXIT_REFUSED: u8 = 128;

/// How long the clearing up after the last daemon may take, which the start of the camp waits for.
const LONGEST_CLEARING: Duration = Duration::from_secs(15);

/// How long the doorman waits for git, and what makes its rooms.
pub struct Settings {
    /// The longest that one command may run before it is asked to end. The time it waits for others does not count.
    pub command_limit: Duration,
    /// The longest that a push may take, which waits for another machine.
    pub push_limit: Duration,
    /// The longest that git may take to read the user's settings.
    pub settings_limit: Duration,
    /// The full path of the program that makes the git rooms. Without it, that is the path this process was started by.
    pub maker: Option<PathBuf>,
}

/// The git doorman of one camp, and what the commands of all its tents have in common.
pub(crate) struct GitDoorman {
    maker: PathBuf,
    camp_folder: PathBuf,
    variables: Variables,
    command_limit: Duration,
    push_limit: Duration,
    settings_limit: Duration,
    faults: Arc<Faults>,
    report: Report,
    tents: Mutex<Tents>,
    /// One turn at a time for each git folder.
    folders: Turns<PathBuf>,
    /// One push at a time for each repository, by the git folder that its worktrees share.
    pushes: Turns<PathBuf>,
    /// The places among the commands that run.
    running: Turns<()>,
    /// Whether a command or a tent is over since `has_let_go` was called last.
    has_let_go: AtomicBool,
}

/// What the doorman knows of a tent that it serves.
pub(crate) struct Tent {
    /// The name that the tent has in its camp.
    name: Vec<u8>,
    /// The finished list of the tent, in its JSON form. It is empty when the doorman takes no calls of the tent.
    list: Vec<u8>,
    /// Empty when the machine has no git.
    git: PathBuf,
    bwrap: PathBuf,
}

/// The tents of the doorman.
#[derive(Default)]
struct Tents {
    /// Those that are served, by name.
    served: HashMap<Vec<u8>, Served>,
    /// What each tent holds in place by its name, also of those without git and those that are not served.
    held: HashMap<Vec<u8>, Holding>,
    /// The threads that served a tent and may not have ended yet.
    ending: Vec<JoinHandle<()>>,
    is_stopped: bool,
}

/// What a tent holds in place, for as long as the process that made it runs.
struct Holding {
    places: TentPlaces,
    maker: Arc<HeldProcess>,
}

impl Tents {
    /// Forgets what each tent held that has ended. A tent of which that cannot be told counts as running.
    fn forget_ended(&mut self) {
        self.held
            .retain(|_, one| !one.maker.has_ended().unwrap_or(false));
    }
}

/// The commands that end after the doorman was stopped.
pub(crate) struct Stopping(Receiver<()>);

impl Stopping {
    /// Returns when every command is over and cleared up after, or when the time `by` has come.
    pub fn wait_until(&self, by: Instant) {
        // Nothing is ever sent, and the other end is dropped when the last command is over.
        let _ = self
            .0
            .recv_timeout(by.saturating_duration_since(Instant::now()));
    }
}

/// The thread that serves a tent, which ends once `ends_it` is dropped.
struct Served {
    ends_it: PipeWriter,
    thread: JoinHandle<()>,
}

impl GitDoorman {
    /// Returns the doorman of the camp with the folder, which serves no tent yet.
    /// `started_by` is the path this process was started by, and `variables` are those that the camp was started with.
    pub fn new(
        camp_folder: &Path,
        started_by: &Path,
        variables: Variables,
        settings: &Settings,
        faults: &Arc<Faults>,
    ) -> Result<Arc<Self>, Vec<u8>> {
        let maker = settings.maker.as_deref().unwrap_or(started_by);
        if !maker.is_absolute() {
            return Err(b"it must be started by the full path of its program".to_vec());
        }
        let told = Arc::clone(faults);
        Ok(Arc::new(Self {
            maker: maker.to_path_buf(),
            camp_folder: camp_folder.to_path_buf(),
            variables,
            command_limit: settings.command_limit,
            push_limit: settings.push_limit,
            settings_limit: settings.settings_limit,
            faults: Arc::clone(faults),
            report: Arc::new(move |words: &[u8]| told.write(words)),
            tents: Mutex::default(),
            folders: Turns::new(1),
            pushes: Turns::new(1),
            running: Turns::new(MOST_RUNNING),
            has_let_go: AtomicBool::new(false),
        }))
    }

    /// Reports whether a command has ended or a tent was forgotten since the last call.
    pub fn has_let_go(&self) -> bool {
        self.has_let_go.swap(false, Ordering::Relaxed)
    }

    /// Clears up after the git commands that a killed daemon of the camp left, and returns why that failed.
    /// No tent may be served before.
    pub fn clear_up_after_the_last(&self) -> Option<Vec<u8>> {
        let by = Instant::now() + LONGEST_CLEARING;
        let error = clear_killed_by(&self.camp_folder, Some(by)).err()?;
        let start: &[u8] = b"the git doorman could not clear up after the last camp daemon: ";
        Some([start, &error].concat())
    }

    /// Returns what the doorman needs to know of the tent with the list. `git` is empty when the machine has none.
    pub fn describe(
        &self,
        name: &[u8],
        list: &List,
        bwrap: PathBuf,
        git: PathBuf,
    ) -> Result<Tent, Vec<u8>> {
        let calls = list.calls_git_doorman();
        let written = calls.then(|| serde_json::to_vec(list)).transpose();
        let written =
            written.map_err(|error| format!("the finished list cannot be written: {error}"))?;
        Ok(Tent {
            name: name.to_vec(),
            list: written.unwrap_or_default(),
            git,
            bwrap,
        })
    }

    /// Learns what the running tent with the name holds in place, until its maker has ended.
    /// No command of another tent takes that away before, also when the tent is not served.
    pub fn know(&self, name: &[u8], list: &List, maker: &Arc<HeldProcess>) {
        let one = Holding {
            places: Arc::new(list.places.clone()),
            maker: Arc::clone(maker),
        };
        let mut tents = self.lock_tents();
        tents.forget_ended();
        tents.held.insert(name.to_vec(), one);
    }

    fn lock_tents(&self) -> MutexGuard<'_, Tents> {
        self.tents.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Serves the tent until it is forgotten or the doorman is stopped.
    /// A tent whose git does not call the doorman gets no socket.
    /// The tent must be known and not served already.
    pub fn serve(self: &Arc<Self>, tent: Tent, socket_folder: &Path) -> Result<(), Vec<u8>> {
        if tent.list.is_empty() {
            return Ok(());
        }
        let listener = listen(socket_folder, SOCKET_NAME)?;
        let failed = |error: io::Error| failure("serve", socket_folder, error);
        let (ended, ends_it) = io::pipe().map_err(failed)?;
        let mut tents = self.lock_tents();
        if tents.is_stopped {
            return Err(b"the git doorman is stopped".to_vec());
        }
        let name = tent.name.clone();
        let calls = TentCalls {
            doorman: Arc::clone(self),
            tent: Arc::new(tent),
        };
        let take = move || {
            // The doorman lets go of the tent in the same way when the tent has ended and when it is itself stopped.
            let ended = Ended {
                tent: ended.as_fd(),
                door: ended.as_fd(),
            };
            let tell = |words: &str| (calls.doorman.report)(words.as_bytes());
            take_calls(listener, ended, &calls, MOST_WAITING, &tell);
        };
        let thread = self.faults.spawn(take).map_err(failed)?;
        tents.served.insert(name, Served { ends_it, thread });
        Ok(())
    }

    /// Stops the commands of the tent with the name, and answers it no longer. It does not wait for their end.
    pub fn forget(&self, name: &[u8]) {
        let mut tents = self.lock_tents();
        if let Some(Served { ends_it, thread }) = tents.served.remove(name) {
            drop(ends_it);
            // A thread that is neither joined nor dropped keeps its stack, also once it has ended.
            tents.ending.retain(|thread| !thread.is_finished());
            tents.ending.push(thread);
        }
        tents.forget_ended();
        self.has_let_go.store(true, Ordering::Relaxed);
    }

    /// Stops the commands of every tent, and serves none from now on. It does not wait for their end.
    pub fn stop(&self) -> Stopping {
        let mut tents = self.lock_tents();
        tents.is_stopped = true;
        let mut threads = std::mem::take(&mut tents.ending);
        // This closes `ends_it` of each.
        threads.extend(tents.served.drain().map(|(_, one)| one.thread));
        let (is_over, over) = mpsc::channel();
        // Without the thread nothing is waited for, and the next daemon clears up.
        let _ = self.faults.spawn(move || {
            for thread in threads {
                // A panic in the thread has ended the process.
                let _ = thread.join();
            }
            drop(is_over);
        });
        Stopping(over)
    }

    /// Runs the command once no other works in the same git folder and there is a place for it.
    /// A push changes nothing in the folder, so it waits only for another push from the same repository,
    /// and no other command waits for it.
    fn carry_out_in_turn(
        &self,
        tent: &Tent,
        request: &Taken,
        asked: &Ends,
    ) -> Result<Done, Vec<u8>> {
        let checkout = find_checkout(&tent.list, request.request().folder.as_bytes())?;
        let is_push = request.command().work == table::Work::Push;
        let (turns, folder, limit) = if is_push {
            (&self.pushes, checkout.common_folder, self.push_limit)
        } else {
            (&self.folders, checkout.git_folder, self.command_limit)
        };
        let _turn = turns.take(folder, asked)?;
        let _place = self.running.take((), asked)?;
        let deadline = Instant::now() + limit;
        let limited = Ends {
            deadline: Some(deadline),
            ..*asked
        };
        let others: Vec<TentPlaces> = {
            let mut tents = self.lock_tents();
            tents.forget_ended();
            let others = tents.held.iter().filter(|(name, _)| **name != tent.name);
            others.map(|(_, one)| Arc::clone(&one.places)).collect()
        };
        let with = commands::Tent {
            list: &tent.list,
            others: &others,
            git: &tent.git,
            bwrap: &tent.bwrap,
            maker: &self.maker,
            camp_folder: &self.camp_folder,
            variables: &self.variables,
            settings_limit: self.settings_limit,
            command_limit: limit,
            report: Arc::clone(&self.report),
        };
        let done = carry_out(&with, request, &limited);
        let is_stopped = Instant::now() >= deadline || asked.is_abandoned();
        if is_stopped && !done.as_ref().is_ok_and(|done| done.code == 0) {
            let what_now = if is_push {
                "the branch may have arrived all the same, which git push tells when it is run again"
            } else {
                "look with git status and git log at what it did"
            };
            let words = format!(
                "git had not ended after {} and was stopped: {what_now}",
                written_duration(limit)
            );
            return Err(words.into_bytes());
        }
        done
    }
}

/// Judges the calls of one tent, each of which holds a request for a command of git as its only word.
struct TentCalls {
    doorman: Arc<GitDoorman>,
    tent: Arc<Tent>,
}

impl Doorman for TentCalls {
    fn judge(&self, call: &Call) -> Result<Work, String> {
        let [request] = call.words.as_slice() else {
            return Err("the git doorman takes one request in a call".to_owned());
        };
        let request = read_request(request.as_bytes());
        let (doorman, tent) = (Arc::clone(&self.doorman), Arc::clone(&self.tent));
        Ok(Work::Code(Box::new(move |streams, end| {
            let ends = end.ends();
            let done = request
                .and_then(|request| doorman.carry_out_in_turn(&tent, &request, &ends))
                .unwrap_or_else(|words| refusal_of(&words));
            let code = done.code;
            // What is said of a command that was cut off here would blame the time limit.
            if !end.has_come_within(Duration::ZERO).unwrap_or(false) {
                pass_on(done, streams, &ends);
            }
            doorman.has_let_go.store(true, Ordering::Relaxed);
            code
        })))
    }
}

/// Returns what tells the agent why nothing came of its command.
fn refusal_of(words: &[u8]) -> Done {
    Done {
        errors: format!("tenter: error: {}\n", escape::text(words)).into_bytes(),
        code: EXIT_REFUSED,
        ..Done::default()
    }
}

/// Writes what git wrote to the streams of the call, for as long as somebody reads it and none of the ends comes.
fn pass_on(done: Done, streams: Streams, ends: &Ends) {
    let mut errors = done.errors;
    if done.is_cut {
        errors.extend_from_slice(
            b"\ntenter: git wrote more than the git doorman passes on, and the rest is left out\n",
        );
    }
    for (stream, content) in [(streams.output, done.output), (streams.errors, errors)] {
        let Ok(mut input) = Input::new(stream, content) else {
            continue;
        };
        while !input.is_done() {
            // An agent that is slow to read, as through a pager, holds up nobody but itself.
            let woke = wait(Some(&mut input), &mut [], &[], ends, None);
            if woke.map_or(true, |wake| wake.has_ended) {
                return;
            }
        }
    }
}

/// Returns a time of whole milliseconds as `tenter` writes one, such as `20s`, `1m0s` or `500ms`.
fn written_duration(time: Duration) -> String {
    let milliseconds = time.as_millis();
    if (1..1000).contains(&milliseconds) {
        return format!("{milliseconds}ms");
    }
    let mut seconds = (time.as_secs() % 60).to_string();
    if !milliseconds.is_multiple_of(1000) {
        let fraction = format!(".{:03}", milliseconds % 1000);
        seconds.push_str(fraction.trim_end_matches('0'));
    }
    match (time.as_secs() / 3600, time.as_secs() / 60 % 60) {
        (0, 0) => format!("{seconds}s"),
        (0, minutes) => format!("{minutes}m{seconds}s"),
        (hours, minutes) => format!("{hours}h{minutes}m{seconds}s"),
    }
}
