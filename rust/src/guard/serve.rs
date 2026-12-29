//! Serves the tents of one camp as a helper of its daemon: it listens for the requests of each tent,
//! answers them, and ends once the daemon closes its socket.

use std::collections::HashMap;
use std::ffi::{OsStr, OsString};
use std::fs::{self, File};
use std::io::{self, ErrorKind, PipeReader, PipeWriter, Read};
use std::os::fd::{AsFd, AsRawFd, OwnedFd};
use std::os::unix::ffi::OsStringExt;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::process::{self, ExitCode};
use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use rustix::event::PollFlags;

use super::commands::{self, carry_out};
use super::judge::find_checkout;
use super::request::{LONGEST_SENDING, Taken, read_request};
use super::rooms::{Done, Report};
use super::turns::Turns;
use super::waiting::{Ends, Input, wait};
use super::{clear_killed_by, failure};
use crate::finished::List;
use crate::helper::{self, Daemon, FromDaemon, Variables};
use crate::list::Text;
use crate::refusal::Refusal;
use crate::shim::request::{Answer, FORM_VERSION};
use crate::{NOT_STARTED, escape};

/// The first argument that asks to guard git for the tents of a camp.
pub const WORD: &str = "guard-git";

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

/// How long the clearing up after the last daemon may take, which is less than the daemon waits for the answer.
const LONGEST_CLEARING: Duration = Duration::from_secs(15);

/// How long the guard waits before it tries again to take a connection.
const PAUSE_AFTER_FAILURE: Duration = Duration::from_secs(1);

/// How long the guard waits for git, and what makes its rooms.
pub struct Settings {
    /// The longest that one command may run before it is asked to end. The time it waits for others does not count.
    pub command_limit: Duration,
    /// The longest that git may take to read the user's settings.
    pub settings_limit: Duration,
    /// The full path of the program that makes the git rooms. Without it, that is the path this process was started by.
    pub maker: Option<PathBuf>,
}

/// What the commands of all tents have in common.
struct Guard {
    maker: PathBuf,
    camp_folder: PathBuf,
    variables: Variables,
    command_limit: Duration,
    settings_limit: Duration,
    report: Report,
    /// One turn at a time for each git folder.
    folders: Turns<PathBuf>,
    /// The places among the commands that run.
    running: Turns<()>,
}

/// A tent that is served.
struct Tent {
    /// The finished list of the tent, in its JSON form.
    list: Vec<u8>,
    git: PathBuf,
    bwrap: PathBuf,
}

/// The thread that serves a tent, which ends once `ends_it` is dropped.
struct Served {
    ends_it: PipeWriter,
    thread: JoinHandle<()>,
}

/// Guards git for the camp with the folder, until the daemon that started this process closes its socket.
/// `started_by` is the name this process was started by.
pub(crate) fn run(
    camp_folder: &OsStr,
    started_by: &OsStr,
    settings: &Settings,
) -> Result<ExitCode, Refusal> {
    let Some((daemon, variables)) = helper::start()? else {
        return Ok(ExitCode::from(NOT_STARTED));
    };
    let maker = settings
        .maker
        .clone()
        .unwrap_or_else(|| PathBuf::from(started_by));
    if !maker.is_absolute() {
        return Err(Refusal::new(
            "the git guard must be started by the full path of its program",
        ));
    }
    helper::note_panics();
    let sender = daemon.sender();
    let report: Report = Arc::new(move |words: &[u8]| sender.report(words));
    let guard = Arc::new(Guard {
        maker,
        camp_folder: PathBuf::from(camp_folder),
        variables,
        command_limit: settings.command_limit,
        settings_limit: settings.settings_limit,
        report: Arc::clone(&report),
        folders: Turns::new(1),
        running: Turns::new(MOST_RUNNING),
    });
    Ok(helper::catch(|| guard.serve(daemon)).unwrap_or_else(|place| end_by_fault(&report, &place)))
}

/// Reports a panic outside the thread of a request, and ends the process.
fn end_by_fault(report: &Report, place: &str) -> ! {
    report(format!("the git guard ended, since tenter has a fault: {place}").as_bytes());
    process::exit(NOT_STARTED.into())
}

impl Guard {
    /// Clears up after the last daemon, says that it is ready, and does what the daemon asks until it is gone.
    /// It returns once every command is over.
    fn serve(self: &Arc<Self>, mut daemon: Daemon) -> ExitCode {
        let sender = daemon.sender();
        let by = Instant::now() + LONGEST_CLEARING;
        let cleared = clear_killed_by(&self.camp_folder, Some(by));
        sender.answer(None);
        if let Err(error) = cleared {
            let start: &[u8] = b"the git guard could not clear up after the last camp daemon: ";
            (self.report)(&[start, &error].concat());
        }
        let mut served: HashMap<Vec<u8>, Served> = HashMap::new();
        let mut ending = Vec::new();
        // Dropping `ends_it` here stops the commands of the tent.
        let mut forget = |served: &mut HashMap<Vec<u8>, Served>, name: &Text| {
            if let Some(Served { ends_it, thread }) = served.remove(name.as_bytes()) {
                drop(ends_it);
                // A thread that is neither joined nor dropped keeps its stack, also once it has ended.
                ending.retain(|thread: &JoinHandle<()>| !thread.is_finished());
                ending.push(thread);
            }
        };
        let code = loop {
            match daemon.next() {
                Ok(Some(FromDaemon::Serve {
                    tent: name,
                    socket_folder,
                    bwrap,
                    git,
                    list,
                })) => {
                    forget(&mut served, &name);
                    let git = git.map(|git| git.as_path().to_path_buf());
                    let tent = Tent {
                        list: Vec::new(),
                        git: git.unwrap_or_default(),
                        bwrap: bwrap.as_path().to_path_buf(),
                    };
                    let refusal = match self.start_serving(tent, &list.0, socket_folder.as_path()) {
                        Ok(started) => {
                            served.extend(started.map(|one| (name.as_bytes().to_vec(), one)));
                            None
                        }
                        Err(words) => Some(words),
                    };
                    sender.serves(&name, refusal);
                }
                Ok(Some(FromDaemon::Forget { tent })) => forget(&mut served, &tent),
                Ok(None) => break ExitCode::SUCCESS,
                Err(words) => {
                    let start =
                        "the git guard ended, since it cannot read what the camp daemon says: ";
                    (self.report)(format!("{start}{words}").as_bytes());
                    break ExitCode::from(NOT_STARTED);
                }
            }
        };
        let threads: Vec<JoinHandle<()>> = served.into_values().map(|one| one.thread).collect();
        for thread in threads.into_iter().chain(ending) {
            // Each thread catches its own panics.
            let _ = thread.join();
        }
        code
    }

    /// Listens for the tent, and starts the thread that serves it. A tent without git gets neither.
    fn start_serving(
        self: &Arc<Self>,
        mut tent: Tent,
        list: &List,
        socket_folder: &Path,
    ) -> Result<Option<Served>, Vec<u8>> {
        if !list
            .programs
            .iter()
            .any(|program| program.name.as_bytes() == GIT_NAME)
        {
            return Ok(None);
        }
        tent.list = serde_json::to_vec(list)
            .map_err(|error| format!("the finished list cannot be written: {error}"))?;
        let listener = listen(socket_folder)?;
        let failed = |error: io::Error| failure("serve", socket_folder, error);
        let (ended, ends_it) = io::pipe().map_err(failed)?;
        let guard = Arc::clone(self);
        let thread = thread::Builder::new()
            .spawn(move || {
                let taken = helper::catch(|| guard.take_connections(&tent, listener, &ended));
                if let Err(place) = taken {
                    end_by_fault(&guard.report, &place);
                }
            })
            .map_err(failed)?;
        Ok(Some(Served { ends_it, thread }))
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
        if let Err(place) = helper::catch(work) {
            let words =
                format!("the git guard cut off a command, since tenter has a fault: {place}");
            (self.report)(words.as_bytes());
        }
    }

    /// Answers the one request that comes on the connection, and closes it.
    /// Once the tent has ended, or the daemon is gone, the connection is closed without an answer.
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

/// Listens on a new socket in the folder, in the place of an earlier one.
fn listen(socket_folder: &Path) -> Result<UnixListener, Vec<u8>> {
    let folder =
        File::open(socket_folder).map_err(|error| failure("open", socket_folder, error))?;
    let socket = socket_folder.join(SOCKET_NAME);
    // The path of a socket has a short limit, which the folder can pass. So it is made through the open folder.
    let mut short = OsString::from(format!("/proc/self/fd/{}/", folder.as_raw_fd())).into_vec();
    short.extend_from_slice(SOCKET_NAME.as_bytes());
    let short = PathBuf::from(OsString::from_vec(short));
    match fs::remove_file(&short) {
        Err(error) if error.kind() != ErrorKind::NotFound => {
            return Err(failure("remove", &socket, error));
        }
        _ => {}
    }
    let listener = UnixListener::bind(&short).map_err(|error| failure("make", &socket, error))?;
    listener
        .set_nonblocking(true)
        .map_err(|error| failure("listen on", &socket, error))?;
    Ok(listener)
}

/// Waits for the next connection, and returns nothing once the ends have come.
fn next_connection(listener: &UnixListener, ends: &Ends) -> Option<UnixStream> {
    let others = [(listener.as_fd(), PollFlags::IN)];
    loop {
        match wait(None, &mut [], &others, ends, None) {
            Ok(wake) if wake.has_ended => return None,
            Ok(wake) if !wake.ready[0] => continue,
            Ok(_) => match listener.accept() {
                Ok((connection, _)) => {
                    if connection.set_nonblocking(true).is_ok() {
                        return Some(connection);
                    }
                    continue;
                }
                Err(error)
                    if matches!(error.kind(), ErrorKind::WouldBlock | ErrorKind::Interrupted) =>
                {
                    continue;
                }
                Err(_) => {}
            },
            Err(_) => {}
        }
        // Such as when this process has too many open files, which can pass.
        let until = Instant::now() + PAUSE_AFTER_FAILURE;
        if wait(None, &mut [], &[], ends, Some(until)).is_ok_and(|wake| wake.has_ended) {
            return None;
        }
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
