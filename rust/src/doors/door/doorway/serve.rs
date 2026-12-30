//! The side of the door that lies outside the tents: it takes the calls of one tent, and has each answered.

use std::io::{self, PipeReader, PipeWriter, Write};
use std::net::Shutdown;
use std::os::fd::{AsFd, AsRawFd, BorrowedFd, OwnedFd};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::PathBuf;
use std::process::Command;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::thread;
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::io::Errno;

use super::group::{Group, NotStarted, begin_marks};
use crate::doors::door::calling::pass::{Theirs, send};
use crate::doors::door::calling::{Call, Outcome};
use crate::doors::git_door::doorman::waiting::Ends;
use crate::faults::catch;
use crate::listening::{Arriving, next_connection, reply};

/// What the one who asked is told when the work was stopped by the end of the door.
const DOOR_ENDED: &str = "tenter stopped it, since the door was started again or the camp stopped";

/// What is done for a call.
pub enum Work {
    /// A program is started in the open folder, which can be one that is open only as a path.
    /// It gets the input, output and errors of the call.
    Program {
        command: Command,
        folder: OwnedFd,
        programs: Arc<Programs>,
    },
    /// Code of this process is called, and returns the exit code.
    /// When the one who asked is gone, its input ends, and nobody reads what it writes.
    /// It is told when the call is over, and must return soon after that.
    Code(Box<dyn FnOnce(Streams, CallEnd) -> u8 + Send>),
}

/// Tells when a call is over: the one who asked is gone, or the tent or the door has ended.
#[derive(Clone, Copy)]
pub struct CallEnd<'a> {
    connection: BorrowedFd<'a>,
    ended: Ended<'a>,
    /// Is set once the code has heard that the call is over.
    is_told: &'a AtomicBool,
}

impl<'a> CallEnd<'a> {
    /// Returns the end of the call as what can end a wait of another sort.
    /// Code that stops early because of it must ask `has_come_within` before it returns.
    pub(crate) fn ends(&self) -> Ends<'a> {
        Ends {
            asker: Some(self.connection),
            ..self.ended.ends()
        }
    }

    /// Waits until the call is over, for at most `longest`, and reports whether it is.
    pub fn has_come_within(&self, longest: Duration) -> io::Result<bool> {
        let is_over = wait_for_end(None, self.connection, self.ended, Some(longest))?.is_some();
        if is_over {
            self.is_told.store(true, Ordering::SeqCst);
        }
        Ok(is_over)
    }
}

/// The streams of a call, on the side of the work.
pub struct Streams {
    pub input: PipeReader,
    pub output: PipeWriter,
    pub errors: PipeWriter,
}

/// Judges the calls that come through a door.
pub trait Doorman: Sync {
    /// Returns what is to be done for the call, or why it is refused.
    /// Every part of the call is from the tent, and can hold anything.
    fn judge(&self, call: &Call) -> Result<Work, String>;
}

/// What holds for every program that runs for a call through a door.
pub struct Programs {
    /// What a program gets to end between the signal that asks and the one that kills.
    pub grace: Duration,
    /// The folder with a mark for each program that runs, which no other door may use.
    pub marks: PathBuf,
}

impl Programs {
    /// Makes the folder for the marks, and first ends each program that an earlier door left running.
    /// `tell` gets words about one that cannot be ended.
    pub fn begin(&self, tell: &dyn Fn(&str)) -> io::Result<()> {
        begin_marks(&self.marks, self.grace, tell)
    }
}

/// What ends the calls of a tent.
#[derive(Clone, Copy)]
pub struct Ended<'a> {
    /// Can be read, or hangs up, once the tent has ended.
    pub tent: BorrowedFd<'a>,
    /// Hangs up once the door is to end.
    pub door: BorrowedFd<'a>,
}

impl<'a> Ended<'a> {
    /// Returns the two as what can end a wait of another sort.
    fn ends(self) -> Ends<'a> {
        Ends {
            tent: Some(self.tent),
            door: Some(self.door),
            ..Ends::default()
        }
    }
}

/// Takes the calls that come on the listener, and has each judged and answered on a thread of its own.
/// At most `most_calls` of them are answered at once.
/// It returns once the tent or the door has ended, and the work of every call is over.
/// The listener is closed as soon as no more calls are taken.
/// `tell` gets words about a fault of tenter's own.
pub fn take_calls(
    listener: UnixListener,
    ended: Ended,
    doorman: &dyn Doorman,
    most_calls: usize,
    tell: &(dyn Fn(&str) + Sync),
) {
    let ends = ended.ends();
    let taken = AtomicUsize::new(0);
    thread::scope(|scope| {
        while let Some(connection) = next_connection(&listener, &ends) {
            let Some(place) = Place::take(&taken, most_calls) else {
                let reason = format!(
                    "{most_calls} commands of this tent run outside already, and that is the most at once: \
                     try again when one has ended"
                );
                reply(connection, &refused(reason), &ends);
                continue;
            };
            let answer = move || {
                let answered = catch(|| answer(&connection, ended, doorman, place));
                let outcome = answered.unwrap_or_else(|fault| {
                    tell(&format!(
                        "a command outside was cut off, since tenter has a fault: {fault}"
                    ));
                    let reason = "tenter has a fault, which .tenter outside the tent tells about";
                    Some(refused(reason.to_owned()))
                });
                if let Some(outcome) = outcome {
                    say(&connection, &outcome);
                }
            };
            // A thread that the system refuses drops the connection, and the one who asked is told so.
            let _ = thread::Builder::new().spawn_scoped(scope, answer);
        }
        // Nobody gets to the socket while the last calls end.
        drop(listener);
    });
}

/// One of the places for calls, which is free again when this is dropped.
struct Place<'a>(&'a AtomicUsize);

impl<'a> Place<'a> {
    /// Takes a place, and returns nothing when `most` are taken.
    fn take(taken: &'a AtomicUsize, most: usize) -> Option<Self> {
        let next = |count| (count < most).then_some(count + 1);
        let took = taken.try_update(Ordering::SeqCst, Ordering::SeqCst, next);
        took.ok().map(|_| Self(taken))
    }
}

impl Drop for Place<'_> {
    fn drop(&mut self) {
        self.0.fetch_sub(1, Ordering::SeqCst);
    }
}

/// Returns the outcome of a call that was refused or stopped for the reason.
fn refused(reason: String) -> Outcome {
    Outcome { code: None, reason }
}

/// Writes the outcome on the connection. When that fails, the one who asked is gone.
fn say(mut connection: &UnixStream, outcome: &Outcome) {
    let content = serde_json::to_vec(outcome).expect("an outcome has a form in JSON");
    let _ = connection.write_all(&content);
}

/// Reads the call on the connection and has it done.
/// It returns what is still to be said, and nothing when that is said or the one who asked is gone.
fn answer(
    connection: &UnixStream,
    ended: Ended,
    doorman: &dyn Doorman,
    place: Place,
) -> Option<Outcome> {
    let arriving = Arriving::on(connection, &ended.ends());
    let judged = Call::read(arriving).and_then(|call| doorman.judge(&call));
    match judged {
        Err(reason) => Some(refused(reason)),
        Ok(Work::Program {
            command,
            folder,
            programs,
        }) => run_program(connection, ended, &programs, place, command, &folder),
        Ok(Work::Code(code)) => run_code(connection, ended, code),
    }
}

/// Opens the pipes of a call, and returns those of the work and those of the one who asked.
fn open_pipes() -> io::Result<(Streams, Theirs)> {
    let (input, their_input) = io::pipe()?;
    let (their_output, output) = io::pipe()?;
    let (their_errors, errors) = io::pipe()?;
    let streams = Streams {
        input,
        output,
        errors,
    };
    let theirs = Theirs {
        input: their_input,
        output: their_output,
        errors: their_errors,
    };
    Ok((streams, theirs))
}

/// Calls the code with the streams, and returns what came of it.
fn run_code(
    connection: &UnixStream,
    ended: Ended,
    code: Box<dyn FnOnce(Streams, CallEnd) -> u8 + Send>,
) -> Option<Outcome> {
    let (streams, theirs) = match open_pipes() {
        Ok(pipes) => pipes,
        Err(error) => return Some(refused(format!("no pipe can be opened: {error}"))),
    };
    send(connection, &theirs).ok()?;
    drop(theirs);
    let connection = connection.as_fd();
    let is_told = AtomicBool::new(false);
    let call_end = CallEnd {
        connection,
        ended,
        is_told: &is_told,
    };
    let code = code(streams, call_end);
    match wait_for_end(None, connection, ended, Some(Duration::ZERO)) {
        // Code that has not heard of the end has done its work.
        Ok(Some(End::Door)) if is_told.load(Ordering::SeqCst) => {
            Some(refused(DOOR_ENDED.to_owned()))
        }
        Ok(None | Some(End::Door)) => Some(Outcome {
            code: Some(code),
            reason: String::new(),
        }),
        Ok(Some(End::Caller | End::Work)) => None,
        Err(error) => Some(refused(format!("it cannot be waited for: {error}"))),
    }
}

/// Runs the program until it ends, the one who asked is gone, or the tent or the door has ended.
/// Whatever is left of its process group is stopped before this returns, but what came of the call is said first.
fn run_program(
    connection: &UnixStream,
    ended: Ended,
    programs: &Programs,
    place: Place,
    mut command: Command,
    folder: &OwnedFd,
) -> Option<Outcome> {
    let (streams, theirs) = match open_pipes() {
        Ok(pipes) => pipes,
        Err(error) => return Some(refused(format!("no pipe can be opened: {error}"))),
    };
    // The new process has the same open folder until it has gone there, whatever a path leads to by then.
    command
        .current_dir(format!("/proc/self/fd/{}", folder.as_raw_fd()))
        .stdin(streams.input)
        .stdout(streams.output)
        .stderr(streams.errors);
    let started = Group::start(&mut command, &programs.marks, programs.grace);
    // It holds the ends of the pipes that only the program is to have.
    drop(command);
    let mut group = match started {
        Ok(group) => group,
        Err(NotStarted::Spawn(error)) => {
            return Some(refused(format!("it cannot be started: {error}")));
        }
        Err(NotStarted::Watch(error)) => {
            // The program has begun, so the one who asked gets the pipes, and hears that it was cut off.
            send(connection, &theirs).ok()?;
            let reason = format!("tenter stopped it, since it could not be watched: {error}");
            return Some(refused(reason));
        }
    };
    send(connection, &theirs).ok()?;
    drop(theirs);
    let leader = Some(group.leader());
    match wait_for_end(leader, connection.as_fd(), ended, None) {
        Ok(Some(End::Work)) => {
            let outcome = match group.exit_code() {
                Ok(code) => Outcome {
                    code: Some(code),
                    reason: String::new(),
                },
                Err(error) => refused(error.to_string()),
            };
            // Whoever hears of the end can call again at once, unless a part of the group still runs.
            if group.is_empty() {
                drop(place);
            }
            say(connection, &outcome);
        }
        Ok(Some(End::Door)) => say(connection, &refused(DOOR_ENDED.to_owned())),
        Ok(Some(End::Caller)) => {}
        Ok(None) => unreachable!("the wait has no limit"),
        Err(error) => say(
            connection,
            &refused(format!("it cannot be waited for: {error}")),
        ),
    }
    // The one who asked reads until this end, and must not wait for what the program left behind.
    let _ = connection.shutdown(Shutdown::Both);
    drop(group);
    None
}

/// What ends the wait for the work of a call.
enum End {
    Work,
    /// The one who asked is gone, or the whole tent is.
    Caller,
    Door,
}

/// Waits until the leader, when one is given, has ended, or there is a reason to stop the work.
/// It waits for at most `longest` when that is given, and returns nothing when that time is over first.
fn wait_for_end(
    leader: Option<BorrowedFd>,
    connection: BorrowedFd,
    ended: Ended,
    longest: Option<Duration>,
) -> io::Result<Option<End>> {
    // Without a leader, the first place is not looked at, and what stands there does not matter.
    let watched = usize::from(leader.is_none());
    let leader = leader.unwrap_or(connection);
    let deadline = longest.map(|longest| Instant::now() + longest);
    let mut files = [
        PollFd::new(&leader, PollFlags::IN),
        // It hangs up when both sides are closed, and not when the caller has only said all.
        PollFd::new(&connection, PollFlags::empty()),
        PollFd::new(&ended.tent, PollFlags::IN),
        PollFd::new(&ended.door, PollFlags::IN),
    ];
    loop {
        let left = deadline.map(|deadline| deadline.saturating_duration_since(Instant::now()));
        let left = left.map(Timespec::try_from).transpose();
        let left = left.map_err(io::Error::other)?;
        let ready = match poll(&mut files[watched..], left.as_ref()) {
            Err(Errno::INTR) => continue,
            polled => polled?,
        };
        if ready == 0 {
            return Ok(None);
        }
        let [work, caller, tent, door] = files.each_ref().map(|file| !file.revents().is_empty());
        if work {
            return Ok(Some(End::Work));
        }
        if caller || tent {
            return Ok(Some(End::Caller));
        }
        if door {
            return Ok(Some(End::Door));
        }
    }
}
