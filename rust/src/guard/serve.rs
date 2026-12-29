//! Serves the tents of one camp as a part of its daemon: it listens for the requests of each tent,
//! and answers them until the tent has ended or the guard is stopped.

use std::collections::HashMap;
use std::io::{self, ErrorKind, PipeReader, PipeWriter, Read};
use std::os::fd::{AsFd, OwnedFd};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::mpsc::{self, Receiver};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use rustix::event::PollFlags;

use super::commands::{self, carry_out};
use super::judge::find_checkout;
use super::request::{LONGEST_SENDING, Taken, read_request};
use super::rooms::{Done, Report};
use super::settings::Variables;
use super::turns::Turns;
use super::waiting::{Ends, Input, wait};
use super::{clear_killed_by, failure};
use crate::escape;
use crate::faults::{Faults, catch};
use crate::finished::List;
use crate::listening::{listen, next_connection};
use crate::shim::request::{Answer, FORM_VERSION};

/// The name of the guard's socket in the socket folder of each tent that holds git.
const SOCKET_NAME: &str = "door";

/// The name of the program that a tent must have to get a socket.
const GIT_NAME: &[u8] = b"git";

/// How many requests a tent may have at once, those that wait for their turn included.
const MOST_WAITING: usize = 16;

/// How many commands run at once for the whole camp.
const MOST_RUNNING: usize = 64;

/// The exit code of a command that the guard refused. Git itself ends with it when it gives up.
const EXIT_REFUSED: i32 = 128;

/// How long the clearing up after the last daemon may take, which the start of the camp waits for.
const LONGEST_CLEARING: Duration = Duration::from_secs(15);

/// How long the guard waits for git, and what makes its rooms.
pub struct Settings {
    /// The longest that one command may run before it is asked to end. The time it waits for others does not count.
    pub command_limit: Duration,
    /// The longest that git may take to read the user's settings.
    pub settings_limit: Duration,
    /// The full path of the program that makes the git rooms. Without it, that is the path this process was started by.
    pub maker: Option<PathBuf>,
}

/// The git guard of one camp, and what the commands of all its tents have in common.
pub(crate) struct Guard {
    maker: PathBuf,
    camp_folder: PathBuf,
    variables: Variables,
    command_limit: Duration,
    settings_limit: Duration,
    faults: Arc<Faults>,
    report: Report,
    tents: Mutex<Tents>,
    /// One turn at a time for each git folder.
    folders: Turns<PathBuf>,
    /// The places among the commands that run.
    running: Turns<()>,
}

/// What the guard knows of a tent that it serves.
pub(crate) struct Tent {
    /// The finished list of the tent, in its JSON form. It is empty when the tent holds no git.
    list: Vec<u8>,
    /// Empty when the machine has no git.
    git: PathBuf,
    bwrap: PathBuf,
}

/// The tents of the guard.
#[derive(Default)]
struct Tents {
    /// Those that are served, by name.
    served: HashMap<Vec<u8>, Served>,
    /// The threads that served a tent and may not have ended yet.
    ending: Vec<JoinHandle<()>>,
    is_stopped: bool,
}

/// The commands that end after the guard was stopped.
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

impl Guard {
    /// Returns the guard of the camp with the folder, which serves no tent yet.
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
            settings_limit: settings.settings_limit,
            faults: Arc::clone(faults),
            report: Arc::new(move |words: &[u8]| told.write(words)),
            tents: Mutex::default(),
            folders: Turns::new(1),
            running: Turns::new(MOST_RUNNING),
        }))
    }

    /// Clears up after the git commands that a killed daemon of the camp left, and returns why that failed.
    /// No tent may be served before.
    pub fn clear_up_after_the_last(&self) -> Option<Vec<u8>> {
        let by = Instant::now() + LONGEST_CLEARING;
        let error = clear_killed_by(&self.camp_folder, Some(by)).err()?;
        let start: &[u8] = b"the git guard could not clear up after the last camp daemon: ";
        Some([start, &error].concat())
    }

    /// Returns what the guard needs to know of the tent with the list. `git` is empty when the machine has none.
    pub fn describe(&self, list: &List, bwrap: PathBuf, git: PathBuf) -> Result<Tent, Vec<u8>> {
        let mut programs = list.programs.iter();
        let holds_git = programs.any(|program| program.name.as_bytes() == GIT_NAME);
        let written = holds_git.then(|| serde_json::to_vec(list)).transpose();
        let written =
            written.map_err(|error| format!("the finished list cannot be written: {error}"))?;
        Ok(Tent {
            list: written.unwrap_or_default(),
            git,
            bwrap,
        })
    }

    fn lock_tents(&self) -> MutexGuard<'_, Tents> {
        self.tents.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Serves the tent with the name until it is forgotten or the guard is stopped. A tent without git gets no socket.
    /// The tent must not be served already.
    pub fn serve(
        self: &Arc<Self>,
        name: &[u8],
        tent: Tent,
        socket_folder: &Path,
    ) -> Result<(), Vec<u8>> {
        if tent.list.is_empty() {
            return Ok(());
        }
        let listener = listen(socket_folder, SOCKET_NAME)?;
        let failed = |error: io::Error| failure("serve", socket_folder, error);
        let (ended, ends_it) = io::pipe().map_err(failed)?;
        let mut tents = self.lock_tents();
        if tents.is_stopped {
            return Err(b"the git guard is stopped".to_vec());
        }
        let guard = Arc::clone(self);
        let thread = self
            .faults
            .spawn(move || guard.take_connections(&tent, listener, &ended))
            .map_err(failed)?;
        tents
            .served
            .insert(name.to_vec(), Served { ends_it, thread });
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

    /// Answers each connection to the tent's socket on a thread of its own, until the tent has ended.
    /// It returns once all those threads have.
    fn take_connections(&self, tent: &Tent, listener: UnixListener, ended: &PipeReader) {
        let waiting = AtomicUsize::new(0);
        let ends = Ends {
            tent: Some(ended.as_fd()),
            ..Ends::default()
        };
        thread::scope(|scope| {
            while let Some(connection) = next_connection(&listener, &ends) {
                // A thread that the system refuses drops the connection, and the place with it.
                let _ = if waiting.load(Ordering::Acquire) < MOST_WAITING {
                    let place = Counted::new(&waiting);
                    thread::Builder::new().spawn_scoped(scope, move || {
                        let _place = place;
                        self.cut_off_on_fault(|| self.serve_one(tent, connection, &ends));
                    })
                } else {
                    thread::Builder::new().spawn_scoped(scope, move || {
                        let words = format!(
                            "this tent has {MOST_WAITING} git commands under way already: try again"
                        );
                        self.cut_off_on_fault(|| {
                            reply(connection, &refusal_of(words.as_bytes()), &ends);
                        });
                    })
                };
            }
            // Nobody gets to the socket while the last commands end.
            drop(listener);
        });
    }

    /// Calls `work` for one request, and reports a panic in it.
    fn cut_off_on_fault(&self, work: impl FnOnce()) {
        if let Err(place) = catch(work) {
            let words =
                format!("the git guard cut off a command, since tenter has a fault: {place}");
            (self.report)(words.as_bytes());
        }
    }

    /// Answers the one request that comes on the connection, and closes it.
    /// Once the tent has ended, or the guard is stopped, the connection is closed without an answer.
    fn serve_one(&self, tent: &Tent, connection: UnixStream, ends: &Ends) {
        let arriving = Arriving {
            connection: &connection,
            until: Instant::now() + LONGEST_SENDING,
            ends: *ends,
        };
        let answer = match read_request(arriving) {
            Ok(request) => {
                let asked = Ends {
                    asker: Some(connection.as_fd()),
                    ..*ends
                };
                let mut answer = None;
                self.cut_off_on_fault(|| answer = Some(self.answer(tent, &request, &asked)));
                answer.unwrap_or_else(|| {
                    refusal_of(
                        b"the git guard has a fault, which .tenter outside the tent tells about",
                    )
                })
            }
            Err(words) => refusal_of(&words),
        };
        // An answer from a command that was cut off here would blame the time limit.
        if !ends.is_abandoned() {
            reply(connection, &answer, ends);
        }
    }

    /// Does what the request asks for in the name of the tent, and returns what the agent is told.
    fn answer(&self, tent: &Tent, request: &Taken, asked: &Ends) -> Answer {
        match self.carry_out_in_turn(tent, request, asked) {
            Ok(done) => {
                let mut errors = done.errors;
                if done.is_cut {
                    errors.extend_from_slice(
                        b"\ntenter: git wrote more than the git guard passes on, and the rest is left out\n",
                    );
                }
                Answer {
                    version: FORM_VERSION,
                    output: Some(done.output.into()),
                    errors: Some(errors.into()),
                    code: done.code.into(),
                }
            }
            Err(words) => refusal_of(&words),
        }
    }

    /// Runs the command once no other works in the same git folder and there is a place for it.
    fn carry_out_in_turn(
        &self,
        tent: &Tent,
        request: &Taken,
        asked: &Ends,
    ) -> Result<Done, Vec<u8>> {
        let checkout = find_checkout(&tent.list, request.request().folder.as_bytes())?;
        let _turn = self.folders.take(checkout.git_folder, asked)?;
        let _place = self.running.take((), asked)?;
        let deadline = Instant::now() + self.command_limit;
        let limited = Ends {
            deadline: Some(deadline),
            ..*asked
        };
        let with = commands::Tent {
            list: &tent.list,
            git: &tent.git,
            bwrap: &tent.bwrap,
            maker: &self.maker,
            camp_folder: &self.camp_folder,
            variables: &self.variables,
            settings_limit: self.settings_limit,
            command_limit: self.command_limit,
            report: Arc::clone(&self.report),
        };
        let done = carry_out(&with, request, &limited);
        let is_stopped = Instant::now() >= deadline || asked.is_abandoned();
        if is_stopped && !done.as_ref().is_ok_and(|done| done.code == 0) {
            let words = format!(
                "git had not ended after {} and was stopped: look with git status and git log at what it did",
                written_duration(self.command_limit)
            );
            return Err(words.into_bytes());
        }
        done
    }
}

/// One of the places that are counted, which is free again when this is dropped.
struct Counted<'a>(&'a AtomicUsize);

impl<'a> Counted<'a> {
    fn new(count: &'a AtomicUsize) -> Self {
        count.fetch_add(1, Ordering::AcqRel);
        Self(count)
    }
}

impl Drop for Counted<'_> {
    fn drop(&mut self) {
        self.0.fetch_sub(1, Ordering::AcqRel);
    }
}

/// A request as it comes on a socket that does not block, until the time is over or one of the ends comes.
struct Arriving<'a> {
    connection: &'a UnixStream,
    until: Instant,
    ends: Ends<'a>,
}

impl Read for Arriving<'_> {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        let others = [(self.connection.as_fd(), PollFlags::IN)];
        let wake = wait(None, &mut [], &others, &self.ends, Some(self.until))?;
        if wake.has_ended {
            return Err(ErrorKind::ConnectionAborted.into());
        }
        if Instant::now() >= self.until {
            return Err(ErrorKind::TimedOut.into());
        }
        let mut connection = self.connection;
        match connection.read(buffer) {
            Err(error) if error.kind() == ErrorKind::WouldBlock => {
                Err(ErrorKind::Interrupted.into())
            }
            read => read,
        }
    }
}

/// Returns the answer that tells the agent why nothing came of its command.
fn refusal_of(words: &[u8]) -> Answer {
    let errors = format!("tenter: error: {}\n", escape::text(words));
    Answer {
        version: FORM_VERSION,
        output: None,
        errors: Some(errors.into_bytes().into()),
        code: EXIT_REFUSED,
    }
}

/// Sends the answer on the connection, and closes it. It gives up when the answer is not taken in time,
/// or one of the ends comes.
fn reply(connection: UnixStream, answer: &Answer, ends: &Ends) {
    let mut content = serde_json::to_vec(answer).expect("an answer has a form in JSON");
    content.push(b'\n');
    // Without the connection, nobody waits for the answer.
    let Ok(mut input) = Input::new(OwnedFd::from(connection), content) else {
        return;
    };
    let until = Instant::now() + LONGEST_SENDING;
    while !input.is_done() && Instant::now() < until {
        let woke = wait(Some(&mut input), &mut [], &[], ends, Some(until));
        if woke.map_or(true, |wake| wake.has_ended) {
            break;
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
