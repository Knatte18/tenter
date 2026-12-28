//! A tent, seen from outside: `bwrap` makes it, and this process waits for it and ends it.

pub(crate) mod open;
mod plan;
pub mod streams;

use std::ffi::OsStr;
use std::io::{self, ErrorKind, PipeReader, Write};
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixStream;
use std::os::unix::process::ExitStatusExt;
use std::process::{Child, Command, ExitCode, ExitStatus};

use rustix::event::{PollFd, PollFlags, poll};
use rustix::io::Errno;
use rustix::process::{Pid, PidfdFlags, pidfd_open};
use serde::Deserialize;

use crate::first::{self, Message, Start};
use crate::list::{List, Program};
use crate::places::{self, Checks};
use crate::refusal::Refusal;
use crate::stay::Signals;
use crate::{escape, kernel, rooms, stay, terminal};
use plan::Finished;
pub use plan::Plan;
use streams::{Carriers, Outside};

/// Makes the tent, runs the program in it, and returns the program's exit code, or 128 and the number of its signal.
///
/// The program gets the soft limit on open files that is given, and the signals. This process stops when it does.
/// A refusal means that the program was never started. Nothing in the tent lives on in either case,
/// but for a moment after a refusal that comes before the tent's first process can be watched.
pub fn run(list: List, open_files: Option<u64>, mut signals: Signals) -> Result<ExitCode, Refusal> {
    let role = rooms::role(&list).unwrap_or_else(|| stay::role(&list));
    let (tent, checks) = Tent::make(&list, &mut signals)?;
    let first_process = read_first_process(&tent.info)?;
    // The first process waits for the start message, so it lives and the number is still its own.
    let watched = pidfd_open(first_process, PidfdFlags::empty()).map_err(|error| {
        Refusal::because(
            "the tent's first process cannot be watched",
            io::Error::from(error),
        )
    })?;
    let name = shown_name(list.program.as_ref());
    let start = Start {
        role,
        socket_folders: stay::socket_folders(&list),
        relays: list.relays,
        program: list.program,
        environment: list.environment,
        search_path: list.search_path,
        start_folder: list.start_folder,
        open_files,
    };
    let refusal = match tent.start(checks, &start, &name, first_process, &mut signals) {
        Ok(carriers) => return tent.finish(carriers, &mut signals, &watched),
        Err(NotStarted::Ended) => {
            let what = "the tent ended before the program was started";
            Refusal::because(what, tent.last_words())
        }
        Err(NotStarted::Refused(refusal)) => {
            drop(tent);
            refusal
        }
    };
    // The refusal is what the user must see, so an error of this wait is left out.
    let _ = wait_for_process(&watched);
    Err(refusal)
}

/// Why a tent that was made has not started its program.
enum NotStarted {
    /// The tent ended first, and only its last words can say why.
    Ended,
    Refused(Refusal),
}

impl From<Refusal> for NotStarted {
    fn from(refusal: Refusal) -> Self {
        Self::Refused(refusal)
    }
}

/// Returns what a refusal calls the program.
fn shown_name(program: Option<&Program>) -> String {
    program.map_or_else(String::new, |program| escape::text(program.name.as_bytes()))
}

/// A tent that is being made, or that is live. It is killed when this is dropped.
struct Tent {
    bwrap: Bwrap,
    streams: Outside,
    /// Leads to the first program in the tent.
    socket: UnixStream,
    /// Where `bwrap` writes the number of the tent's first process.
    info: PipeReader,
}

/// The running `bwrap`, which takes the tent with it when it is killed.
struct Bwrap(Child);

impl Drop for Bwrap {
    fn drop(&mut self) {
        // Both fail only when it has ended already.
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

impl Tent {
    /// Makes the tent, and returns it with the checks of its mounts once its first program waits for the start message.
    fn make(list: &List, signals: &mut Signals) -> Result<(Self, Checks), Refusal> {
        loop {
            let (tent, checks) = Self::begin(list)?;
            signals.wait_before_start(&tent.socket)?;
            match Message::read(&tent.socket) {
                Ok(Message::Ready) => return Ok((tent, checks)),
                Ok(_) => {
                    return Err(Refusal::new(
                        "the first program in the tent did not say that it was ready",
                    ));
                }
                // bwrap found nothing to cover where the socket was, and a new try leaves that one out.
                Err(_) if checks.has_lost_socket() => {}
                Err(_) => {
                    let said = tent.last_words();
                    return Err(Refusal::because("bwrap could not make the tent", said));
                }
            }
        }
    }

    /// Starts `bwrap`, and gives it what it needs to make the tent.
    fn begin(list: &List) -> Result<(Self, Checks), Refusal> {
        let failed = |error| Refusal::because("the tent cannot be begun", error);
        let mut plan = Plan::of(list)?;
        let (socket, their_socket) = UnixStream::pair().map_err(failed)?;
        let their_socket = plan.pass(their_socket.into())?;
        let (info, their_info) = io::pipe().map_err(failed)?;
        let their_info = plan.pass(their_info.into())?;
        plan.add(&[b"--info-fd", their_info.as_bytes()]);
        let (their_arguments, arguments) = io::pipe().map_err(failed)?;
        let their_arguments = plan.pass(their_arguments.into())?;
        let Finished {
            arguments: planned,
            files,
            checks,
        } = plan.finish()?;
        let (streams, inside) = terminal::open().map_err(failed)?;

        let mut command = Command::new(OsStr::from_bytes(list.bwrap.as_bytes()));
        command
            .args(["--args", &their_arguments, "--"])
            .args([plan::OWN_FILE, first::WORD, &their_socket])
            .env_clear()
            .current_dir("/")
            .stdin(inside.input)
            .stdout(inside.output)
            .stderr(inside.errors);
        let bwrap = kernel::start_with_files(command, &files)
            .map_err(|error| Refusal::because("bwrap cannot be started", error))?;
        // The end of the tent is seen only when nobody outside holds its ends too.
        drop(files);
        let tent = Self {
            bwrap: Bwrap(bwrap),
            streams,
            socket,
            info,
        };
        if hand_over(&planned, arguments).is_err() {
            let said = tent.last_words();
            return Err(Refusal::because("bwrap could not make the tent", said));
        }
        Ok((tent, checks))
    }

    /// Checks the mounts, makes ready all that carries input and output, and has the first program start the program.
    /// A refusal calls the program `name`.
    fn start(
        &self,
        checks: Checks,
        start: &Start,
        name: &str,
        first_process: Pid,
        signals: &mut Signals,
    ) -> Result<Carriers, NotStarted> {
        places::check_mounts(checks, first_process)?;
        // All that can fail is done before the program runs.
        let carriers = Carriers::ready()
            .map_err(|error| Refusal::because("input and output cannot be carried", error))?;
        signals.keep_for_program()?;
        self.start_program(start, name)?;
        Ok(carriers)
    }

    /// Has the first program do what the start message says, and returns when the program runs.
    /// A refusal calls the program `name`.
    fn start_program(&self, start: &Start, name: &str) -> Result<(), NotStarted> {
        start
            .send(&self.socket)
            .map_err(|error| match error.kind() {
                ErrorKind::BrokenPipe | ErrorKind::ConnectionReset => NotStarted::Ended,
                _ => Refusal::because(
                    "the first program in the tent takes no start message",
                    error,
                )
                .into(),
            })?;
        let mut said = Message::read(&self.socket);
        if matches!(said, Ok(Message::Becoming)) {
            said = Message::read(&self.socket);
            // The kernel closed the other end when the program took over.
            if said.is_err() {
                return Ok(());
            }
        }
        let reason = match said {
            Ok(Message::Started) => return Ok(()),
            Ok(Message::NotFound) => format!("the tent has no program {name}"),
            Ok(Message::NotStarted(number)) => {
                let error = io::Error::from_raw_os_error(number);
                format!("{name} cannot be started in the tent: {error}")
            }
            Ok(_) => {
                format!("the first program in the tent did not say whether it started {name}")
            }
            Err(error)
                if matches!(
                    error.kind(),
                    ErrorKind::UnexpectedEof | ErrorKind::ConnectionReset
                ) =>
            {
                return Err(NotStarted::Ended);
            }
            Err(error) => format!("the first program in the tent cannot be heard: {error}"),
        };
        Err(Refusal::new(reason).into())
    }

    /// Carries input, output and signals until the tent is gone, and returns the exit code of the program.
    /// `first_process` is the open first process of the tent.
    fn finish(
        mut self,
        carriers: Carriers,
        signals: &mut Signals,
        first_process: &OwnedFd,
    ) -> Result<ExitCode, Refusal> {
        let failed = |error| Refusal::because("the tent cannot be waited for", error);
        let carried = carriers.carry(self.streams);
        let told = signals.follow(&self.socket).map_err(failed)?;
        let status = self.bwrap.0.wait().map_err(failed)?;
        // `bwrap` can end a moment before the first process does, and with that one all others are gone.
        wait_for_process(first_process).map_err(failed)?;
        if let Err(error) = carried.wait() {
            // Nobody is left to tell when the errors have no reader either.
            let _ = writeln!(
                io::stderr(),
                "tenter: warning: the program's output could not all be written: {error}"
            );
        }
        Ok(ExitCode::from(told.unwrap_or_else(|| code_of(status))))
    }

    /// Waits until `bwrap` has ended by itself, and returns what it said, or how it ended when it said nothing.
    fn last_words(mut self) -> String {
        drop(self.socket);
        let ended = self.bwrap.0.wait();
        let said = self.streams.read_errors().unwrap_or_default();
        let said = said.trim_ascii();
        match ended {
            _ if !said.is_empty() => escape::text(said),
            Ok(status) => format!("it ended with {status}, and gave no reason"),
            Err(error) => format!("it cannot be waited for: {error}"),
        }
    }
}

/// Writes the arguments to `bwrap`, which mounts nothing until it has read them all.
fn hand_over(arguments: &[Vec<u8>], mut to: impl Write) -> io::Result<()> {
    let mut text = Vec::new();
    for argument in arguments {
        text.extend_from_slice(argument);
        text.push(0);
    }
    to.write_all(&text)
}

/// Returns the number that the tent's first process has outside.
fn read_first_process(info: &PipeReader) -> Result<Pid, Refusal> {
    /// What `bwrap` tells about the tent.
    #[derive(Deserialize)]
    struct Info {
        #[serde(rename = "child-pid")]
        child_pid: i32,
    }
    let mut told = serde_json::Deserializer::from_reader(info).into_iter::<Info>();
    let told = told.next().and_then(Result::ok);
    told.and_then(|info| Pid::from_raw(info.child_pid))
        .ok_or_else(|| Refusal::new("bwrap did not say which process is the tent's first"))
}

/// Returns when the open process has ended.
fn wait_for_process(process: &OwnedFd) -> io::Result<()> {
    loop {
        match poll(&mut [PollFd::new(process, PollFlags::IN)], None) {
            Ok(_) => return Ok(()),
            Err(Errno::INTR) => {}
            Err(error) => return Err(error.into()),
        }
    }
}

/// Returns the exit code of a process that has ended, or 128 and the number of the signal that ended it.
pub fn code_of(status: ExitStatus) -> u8 {
    let code = status
        .code()
        .or_else(|| status.signal().map(|signal| 128 + signal));
    code.and_then(|code| u8::try_from(code).ok())
        .expect("a process that has ended has a code or a signal, and both are small")
}
