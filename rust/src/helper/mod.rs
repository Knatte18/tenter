//! The camp daemon's side of the process that helps it: how it is started, what passes between the two,
//! and how it is ended.

mod messages;

use std::collections::HashMap;
use std::ffi::OsString;
use std::io::{self, ErrorKind, Read, Write};
use std::net::Shutdown;
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixStream;
use std::path::Path;
use std::process::{Command, ExitStatus, Stdio};
use std::sync::{Condvar, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use rustix::event::PollFlags;
use rustix::process::{Signal, pidfd_send_signal};
use serde::Serialize;
use serde::de::DeserializeOwned;

use crate::doors::door::waiting::{Ends, MOST_SAID, Output, Running, wait};
use crate::finished::Network;
use crate::kernel;
use crate::list::{Bytes, Object};
use crate::login::timing::Outcome;
use messages::{First, FromDaemon, FromHelper, Head, Ready, VERSION};

/// The most bytes that one message holds.
const LONGEST_LINE: usize = 1 << 20;

/// How many bytes are read at a time.
const CHUNK: usize = 8 << 10;

/// The longest wait of one write, so that a call off ends a write that is not taken.
const LONGEST_WRITE_WAIT: Duration = Duration::from_secs(1);

/// What a program in Go writes to its errors, in small letters, when it ends because it gets no more memory.
const LACKS_MEMORY: [&str; 3] = [
    "out of memory",
    "cannot allocate memory",
    "failed to reserve page summary memory",
];

/// How long a helper is waited for.
#[derive(Clone, Copy)]
pub struct Waits {
    /// The longest wait for the helper to be ready, for it to take a message, and for its answer about a tent.
    pub answer: Duration,
    /// The longest wait for its end.
    pub end: Duration,
}

/// Why a helper does not do what it was asked.
pub(crate) enum Undone {
    /// The daemon waits for nothing more, since it is to end.
    CalledOff,
    /// The helper refused or failed, for this reason. The words can hold bytes of the helper as they are.
    Because(Vec<u8>),
}

/// What a helper asks of its daemon.
pub(crate) enum Asked {
    /// Write the words in the file of faults.
    Report(Vec<u8>),
    /// Say when the login of the entry of the tent is renewed, in an answer with the number.
    Wait {
        number: u64,
        tent: Vec<u8>,
        entry: usize,
    },
}

/// A process that helps the daemon.
/// Once it has failed it stays so, and every later wait for it ends with the same reason.
pub(crate) struct Helper {
    socket: UnixStream,
    /// Is held while a message is written.
    sending: Mutex<()>,
    process: OwnedFd,
    waits: Waits,
    state: Mutex<State>,
    /// Is told of every change of the state.
    changed: Condvar,
    on_failure: OnFailure,
}

/// Is called once with the reason when a helper fails.
type OnFailure = Box<dyn Fn(&[u8]) + Send + Sync>;

/// The refusal in an answer, when the answer has one.
type Refusal = Option<Vec<u8>>;

#[derive(Default)]
struct State {
    /// The answer to the first message, once it has come.
    ready: Option<Refusal>,
    /// The commit that the helper says it was built from.
    commit: Option<Vec<u8>>,
    /// The tents that the helper was asked to serve, by name, each with the answer once that has come.
    asked: HashMap<Vec<u8>, Option<Refusal>>,
    failure: Option<Vec<u8>>,
    is_called_off: bool,
    /// Whether the process has been waited for, and all that it said was read.
    is_gone: bool,
}

/// What a helper says, and how its process ends.
pub(crate) struct Voice {
    socket: UnixStream,
    process: Running,
    /// What the process writes to its errors.
    errors: Output,
    /// The start of a message whose end has not come.
    line: Vec<u8>,
}

impl Helper {
    /// Starts the command as a helper, and sends it the first message.
    /// It gets its socket to the daemon as number 3 and the lock as number 4.
    /// `on_failure` is called once, with the reason, when the helper fails.
    /// The kernel kills the helper when the calling thread ends, so that thread must live as long as the helper should.
    pub fn start(
        command: &[OsString],
        lock: BorrowedFd,
        waits: Waits,
        on_failure: impl Fn(&[u8]) + Send + Sync + 'static,
    ) -> io::Result<(Self, Voice)> {
        let (socket, theirs) = UnixStream::pair()?;
        let (program, arguments) = command.split_first().ok_or(ErrorKind::InvalidInput)?;
        let mut command = Command::new(program);
        command
            .args(arguments)
            .current_dir("/")
            .env_clear()
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::piped());
        let mut child = kernel::start_with_numbered_files(command, &[theirs.as_fd(), lock])?;
        drop(theirs);
        let errors = child.stderr.take().expect("the errors are a pipe");
        let process = Running::new(child)?;
        let voice = Voice {
            socket: socket.try_clone()?,
            errors: Output::new(errors, MOST_SAID)?,
            line: Vec::new(),
            process,
        };
        let helper = Self {
            socket,
            sending: Mutex::new(()),
            process: voice.process.held().try_clone_to_owned()?,
            waits,
            state: Mutex::default(),
            changed: Condvar::new(),
            on_failure: Box::new(on_failure),
        };
        helper.send(&First {
            version: VERSION,
            environment: [],
        });
        Ok((helper, voice))
    }

    fn lock_state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Changes the state, and wakes everyone who waits for something in it.
    fn change<Done>(&self, change: impl FnOnce(&mut State) -> Done) -> Done {
        let done = change(&mut self.lock_state());
        self.changed.notify_all();
        done
    }

    /// Waits until the helper is ready.
    pub fn wait_until_ready(&self) -> Result<(), Undone> {
        self.wait_for_answer(|state| state.ready.take())
    }

    /// Returns the commit that a ready helper says it was built from, and nothing when it does not know that.
    pub fn commit(&self) -> Option<Vec<u8>> {
        self.lock_state().commit.clone()
    }

    /// Asks the helper to serve the tent with the name, and returns once it does.
    /// Nobody else may ask about that tent meanwhile.
    pub fn serve(
        &self,
        name: &[u8],
        socket_folder: &Path,
        network: &Network,
    ) -> Result<(), Undone> {
        self.change(|state| state.asked.insert(name.to_vec(), None));
        self.send(&FromDaemon::Serve {
            tent: Bytes::from(name.to_vec()),
            socket_folder: Bytes::from(socket_folder.as_os_str().as_bytes().to_vec()),
            network,
        });
        self.wait_for_answer(|state| {
            let answer = state.asked.get_mut(name)?.take()?;
            state.asked.remove(name);
            Some(answer)
        })
    }

    /// Tells the helper that the tent with the name has ended.
    pub fn forget(&self, name: &[u8]) {
        let tent = Bytes::from(name.to_vec());
        self.send(&FromDaemon::Forget { tent });
    }

    /// Answers the helper's question about a login that has the number.
    pub fn answer_wait(&self, number: u64, result: Outcome) {
        self.send(&FromDaemon::Waited { number, result });
    }

    /// Ends every wait for the helper to take a message or to answer, now and from now on.
    /// No message is written after this, and one that is being written can be cut off.
    pub fn call_off(&self) {
        self.change(|state| state.is_called_off = true);
    }

    /// Reports whether the waits for the helper were ended.
    pub fn is_called_off(&self) -> bool {
        self.lock_state().is_called_off
    }

    /// Returns why the helper failed, when it did.
    pub fn failure(&self) -> Option<Vec<u8>> {
        self.lock_state().failure.clone()
    }

    /// Waits until `take` finds an answer in the state, and returns the refusal in it or why none came.
    /// A helper that gives none in time has failed.
    fn wait_for_answer(
        &self,
        mut take: impl FnMut(&mut State) -> Option<Refusal>,
    ) -> Result<(), Undone> {
        let deadline = Instant::now() + self.waits.answer;
        let mut state = self.lock_state();
        loop {
            // An answer that came before a failure still counts.
            if let Some(refusal) = take(&mut state) {
                return refusal.map_or(Ok(()), |reason| Err(Undone::Because(reason)));
            }
            if state.is_called_off {
                return Err(Undone::CalledOff);
            }
            if let Some(reason) = &state.failure {
                return Err(Undone::Because(reason.clone()));
            }
            let left = deadline.saturating_duration_since(Instant::now());
            if left.is_zero() {
                drop(state);
                self.fail(b"it gave no answer in time");
                state = self.lock_state();
                continue;
            }
            let waited = self.changed.wait_timeout(state, left);
            state = waited.unwrap_or_else(PoisonError::into_inner).0;
        }
    }

    /// Has the helper count as failed for the reason, unless it does already.
    fn fail(&self, reason: &[u8]) {
        let is_first = self.change(|state| {
            let is_first = state.failure.is_none();
            state.failure.get_or_insert_with(|| reason.to_vec());
            is_first
        });
        if is_first {
            (self.on_failure)(reason);
        }
    }

    /// Writes the message on a line of its own, unless the helper has failed or the waits for it were called off.
    /// A helper that does not take it in time has failed.
    fn send(&self, message: &impl Serialize) {
        let mut line = serde_json::to_vec(message).expect("a message has a form in JSON");
        line.push(b'\n');
        let _sending = self.sending.lock().unwrap_or_else(PoisonError::into_inner);
        if self.failure().is_some() || self.is_called_off() {
            return;
        }
        let by = Instant::now() + self.waits.answer;
        let written = write_by(&self.socket, &line, by, || self.is_called_off());
        // Any other error means that the other end is closed, and whoever reads there finds out why.
        if written.is_err_and(|error| error.kind() == ErrorKind::TimedOut) {
            self.fail(b"it reads no more");
        }
    }

    /// Tells the helper that nothing more comes, and returns when its process is gone.
    /// It is killed when it is still there at the time `by`. What it reports until then is still taken.
    pub fn end(&self, by: Instant) {
        // This fails for a socket that is closed already.
        let _ = self.socket.shutdown(Shutdown::Write);
        let mut state = self.lock_state();
        while !state.is_gone {
            let left = by.saturating_duration_since(Instant::now());
            if left.is_zero() {
                // This fails for a process that has been waited for.
                let _ = pidfd_send_signal(&self.process, Signal::KILL);
                let waited = self.changed.wait(state);
                state = waited.unwrap_or_else(PoisonError::into_inner);
            } else {
                let waited = self.changed.wait_timeout(state, left);
                state = waited.unwrap_or_else(PoisonError::into_inner).0;
            }
        }
    }

    /// Acts on one line of the helper, and has `hear` do what it asks of the daemon.
    fn take(
        &self,
        line: &[u8],
        hear: &impl Fn(Asked) -> Result<(), Vec<u8>>,
    ) -> Result<(), Vec<u8>> {
        let head: Head = parse(line)?;
        if head.message.is_none() {
            if head.version != Some(VERSION) {
                let words = b"it is of another version of tenter: \
                    install all of tenter's files from the same version";
                return Err(words.to_vec());
            }
            return self.take_ready(parse(line)?);
        }
        match parse(line)? {
            FromHelper::Serves { tent, refusal } => {
                let refusal = refusal.map(|reason| reason.as_bytes().to_vec());
                let is_asked = self.change(|state| match state.asked.get_mut(tent.as_bytes()) {
                    Some(answer @ None) => {
                        *answer = Some(refusal);
                        true
                    }
                    _ => false,
                });
                let words = b"it answered about a tent that it was not asked about";
                is_asked.then_some(()).ok_or_else(|| words.to_vec())
            }
            FromHelper::Wait {
                number,
                tent,
                entry,
            } => hear(Asked::Wait {
                number,
                tent: tent.as_bytes().to_vec(),
                entry,
            }),
            FromHelper::Report { text } => hear(Asked::Report(text.as_bytes().to_vec())),
        }
    }

    /// Takes the answer to the first message, of which there is only one.
    fn take_ready(&self, answer: Ready) -> Result<(), Vec<u8>> {
        let bytes = |text: Bytes| text.as_bytes().to_vec();
        self.change(|state| {
            if state.ready.is_some() {
                return Err(b"it answered the first message twice".to_vec());
            }
            state.commit = answer.commit.map(bytes);
            state.ready = Some(answer.refusal.map(bytes));
            Ok(())
        })
    }
}

/// Returns the object that the line of a helper holds.
fn parse<Message: DeserializeOwned>(line: &[u8]) -> Result<Message, Vec<u8>> {
    let read = serde_json::from_slice(line).map(|Object(message)| message);
    read.map_err(|error| format!("it said what cannot be read: {error}").into_bytes())
}

/// Writes all of the line by the time given, and gives the error `TimedOut` when that is not done.
/// It stops without an error, with the line cut off, once `is_called_off` returns true.
fn write_by(
    mut socket: &UnixStream,
    line: &[u8],
    by: Instant,
    is_called_off: impl Fn() -> bool,
) -> io::Result<()> {
    let mut left = line;
    while !left.is_empty() && !is_called_off() {
        let time = by.saturating_duration_since(Instant::now());
        if time.is_zero() {
            return Err(ErrorKind::TimedOut.into());
        }
        socket.set_write_timeout(Some(time.min(LONGEST_WRITE_WAIT)))?;
        match socket.write(left) {
            Ok(count) => left = &left[count..],
            Err(error)
                if matches!(error.kind(), ErrorKind::WouldBlock | ErrorKind::Interrupted) => {}
            Err(error) => return Err(error),
        }
    }
    Ok(())
}

/// Returns the words that say how a helper ended, with the first line of `said`, which it wrote to its errors.
/// They name the likely cause when that tells of a lack of memory.
fn how_it_ended(status: ExitStatus, said: &[u8]) -> Vec<u8> {
    let mut words = format!("it ended with {status}").into_bytes();
    let mut lines = said.split(|&byte| byte == b'\n').map(<[u8]>::trim_ascii);
    if let Some(first) = lines.find(|line| !line.is_empty()) {
        words.extend_from_slice(b": ");
        words.extend_from_slice(first);
    }
    let said = String::from_utf8_lossy(said).to_lowercase();
    if LACKS_MEMORY.iter().any(|sign| said.contains(sign)) {
        words.extend_from_slice(
            b": the likely cause is the limits on memory of the shell that tenter up runs in, \
              which ulimit -a shows",
        );
    }
    words
}

impl Voice {
    /// Acts on what the helper says until its process has ended, and has the helper count as failed then.
    /// `hear` does what the helper asks of the daemon, without waiting for the helper.
    /// Its error says why the helper may not ask that, and the helper has then failed.
    pub fn follow(mut self, helper: &Helper, hear: impl Fn(Asked) -> Result<(), Vec<u8>>) {
        let how = match self.follow_to_the_end(helper, &hear) {
            Ok(()) => {
                self.errors.drain();
                self.process.wait()
            }
            Err(error) => Err(error),
        };
        let reason = match how {
            Ok(status) => how_it_ended(status, &self.errors.kept),
            Err(error) => format!("it can be heard no longer: {error}").into_bytes(),
        };
        // This kills a process that is still there.
        drop(self.process);
        helper.fail(&reason);
        helper.change(|state| state.is_gone = true);
    }

    /// Acts on what the helper says, and returns when its process has ended and nothing more can be read.
    fn follow_to_the_end(
        &mut self,
        helper: &Helper,
        hear: &impl Fn(Asked) -> Result<(), Vec<u8>>,
    ) -> io::Result<()> {
        // The time by which a process that has closed its socket must end.
        let mut closed_until = None;
        let mut is_open = true;
        loop {
            let mut others = vec![(self.process.held(), PollFlags::IN)];
            if is_open {
                others.push((self.socket.as_fd(), PollFlags::IN));
            }
            let errors = &mut [&mut self.errors];
            let wake = wait(None, errors, &others, &Ends::default(), closed_until)?;
            if wake.ready.get(1) == Some(&true) {
                is_open = self.read(helper, hear)?;
                if !is_open {
                    closed_until = Some(Instant::now() + helper.waits.end);
                }
            } else if wake.ready[0] {
                return Ok(());
            } else if closed_until.is_some_and(|until| Instant::now() >= until) {
                closed_until = None;
                helper.fail(b"it closed its socket");
            }
        }
    }

    /// Reads what can be read now from the socket, acts on each whole line, and reports whether more can come.
    /// What a helper says after it has failed is passed over.
    fn read(
        &mut self,
        helper: &Helper,
        hear: &impl Fn(Asked) -> Result<(), Vec<u8>>,
    ) -> io::Result<bool> {
        let mut chunk = [0; CHUNK];
        let count = match self.socket.read(&mut chunk) {
            Err(error) if error.kind() == ErrorKind::Interrupted => return Ok(true),
            // A helper that ends with something unread resets the socket.
            Err(error) if error.kind() == ErrorKind::ConnectionReset => 0,
            read => read?,
        };
        let mut rest = &chunk[..count];
        while let Some(end) = rest.iter().position(|&byte| byte == b'\n') {
            self.line.extend_from_slice(&rest[..end]);
            rest = &rest[end + 1..];
            let line = std::mem::take(&mut self.line);
            if helper.failure().is_none()
                && let Err(reason) = helper.take(&line, hear)
            {
                helper.fail(&reason);
            }
        }
        if self.line.len() + rest.len() > LONGEST_LINE {
            helper.fail(b"it said more than a message holds");
            self.line.clear();
        } else {
            self.line.extend_from_slice(rest);
        }
        Ok(count > 0)
    }
}
