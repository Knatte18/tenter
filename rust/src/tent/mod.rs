//! A tent, seen from outside: `bwrap` makes it, and this process waits for it and ends it.

mod ground;
pub(crate) mod open;
mod plan;

use std::ffi::OsStr;
use std::io::{self, ErrorKind, PipeReader};
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixStream;
use std::os::unix::process::ExitStatusExt;
use std::process::{Child, Command, ExitStatus};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::io::Errno;
use rustix::process::{Pid, PidfdFlags, pidfd_open};
use serde::Deserialize;

use crate::camp::process::kill_rest_of_session;
use crate::doors::outside_door::caller::NAMES_FOLDER;
use crate::ending::{Outcome, write_first_process};
use crate::filter::Made;
use crate::first::{self, Message, Role, Start};
use crate::list::{FullPath, List};
use crate::places::{self, Checks};
use crate::refusal::Refusal;
use crate::rooms::Orders;
use crate::stay::Signals;
use crate::terminal::{self, Carriers, Outside};
use crate::{escape, kernel, rooms, stay};
use ground::Ground;
use plan::Finished;
pub use plan::Plan;

/// Makes the tent and runs the program in it, or has the tent take `orders` until no more can come.
/// It only makes and checks the tent when there is neither.
/// The exit code of a program that a signal ended is 128 and the number of the signal.
///
/// Each program gets the soft limit on open files that is given.
/// The program of the list also gets the signals,
/// and this process stops when that program does, unless the program took the place of the first one.
/// When the program cannot be waited for, it is killed,
/// and the error takes the place of the one about lost output.
/// A refusal means that no program was started. Nothing in the tent lives on in either case,
/// but for a moment after a refusal that comes before the tent's first process can be watched.
pub fn run(
    mut list: List,
    orders: Option<Orders>,
    open_files: Option<u64>,
    mut signals: Signals,
) -> Result<Outcome, Refusal> {
    let ground = Ground::of(&list)?;
    let (tent, checks) = Tent::make(&list, &ground, orders.as_ref(), &mut signals)?;
    let first_process = read_first_process(&tent.info)?;
    let file = list.first_process_file.as_ref();
    let (tent, watched) = watch_and_check(tent, checks, first_process, file)?;
    if list.program.is_none() && orders.is_none() {
        drop(tent);
        // The tent is made and checked, which an error of this wait does not change.
        let _ = wait_for_process(&watched);
        return Ok(Outcome::Made);
    }
    // Whoever gives the orders sees the end of the first program only when this process holds their socket no longer.
    drop(orders);
    if list.kind == Made::Tent {
        // It comes last, so that it hides no program that the policy lists.
        let folder = FullPath::known(plan::SEARCHED_FOLDER);
        list.finished.search_path.push(folder);
        if !list.finished.outside_names.is_empty() {
            // It comes first, since a name that the policy lists for outside wins over a program in the tent.
            let names = FullPath::known(NAMES_FOLDER);
            list.finished.search_path.insert(0, names);
        }
    }
    let start = Start {
        role: role(list.kind),
        socket_folders: stay::socket_folders(&list),
        relays: list.relays,
        program: list.program,
        environment: list.finished.environment,
        search_path: list.finished.search_path,
        start_folder: list.finished.start_folder,
        open_files,
    };
    let refusal = match tent.start(&start, &mut signals) {
        Ok(carriers) => {
            return Ok(tent.finish(carriers, &mut signals, &start.role, first_process, &watched));
        }
        Err(NotStarted::Ended) => Refusal::EndedEarly {
            said: tent.last_words(),
        },
        Err(NotStarted::Refused(refusal)) => {
            drop(tent);
            refusal
        }
    };
    // The refusal is what the user must see, so an error of this wait is left out.
    let _ = wait_for_process(&watched);
    Err(refusal)
}

/// Opens the tent's first process, checks the mounts of the tent, and writes that process to the file, if one is given.
/// Returns the tent with the opened process.
/// A tent that ends meanwhile is refused as one that ended early.
fn watch_and_check(
    mut tent: Tent,
    checks: Checks,
    first_process: Pid,
    file: Option<&FullPath>,
) -> Result<(Tent, OwnedFd), Refusal> {
    // The first process waits for the start message, so while it lives the number is still its own.
    let watched = match pidfd_open(first_process, PidfdFlags::empty()) {
        Ok(watched) => watched,
        // It has ended, and the tent ends with it.
        Err(Errno::SRCH) => {
            return Err(Refusal::EndedEarly {
                said: tent.last_words(),
            });
        }
        Err(error) => {
            return Err(Refusal::because(
                "the tent's first process cannot be watched",
                io::Error::from(error),
            ));
        }
    };
    let checked = places::check_mounts(checks, first_process)
        .and_then(|()| write_first_process(file, first_process));
    let Err(refusal) = checked else {
        return Ok((tent, watched));
    };
    // A check of a tent that is ending fails for that reason alone.
    let refusal = if tent.has_ended(&watched) {
        Refusal::EndedEarly {
            said: tent.last_words(),
        }
    } else {
        drop(tent);
        refusal
    };
    // The refusal is what the user must see, so an error of this wait is left out.
    let _ = wait_for_process(&watched);
    Err(refusal)
}

/// Returns what the first program does in a tent of the kind.
fn role(kind: Made) -> Role {
    match kind {
        Made::Tent => Role::Stays,
        Made::RoomForTheCommand => Role::Becomes,
        Made::RoomForQuestions => Role::Serves,
    }
}

/// How long a tent that is ending has to show it: its processes lose what `/proc` holds of them a moment before.
const ENDING_TIME: Timespec = Timespec {
    tv_sec: 0,
    tv_nsec: 100_000_000,
};

/// The exit code of a program that `SIGKILL` ended.
const KILLED: u8 = 128 + 9;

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

/// A tent that is being made, or that is live. It is killed when this is dropped.
struct Tent {
    bwrap: Bwrap,
    streams: Outside,
    /// Leads to the first program in the tent.
    socket: UnixStream,
    /// Where `bwrap` writes the number of the tent's first process.
    info: PipeReader,
}

/// The running `bwrap`, which leads a session of its own. It is killed with the tent when this is dropped.
struct Bwrap(Child);

impl Drop for Bwrap {
    fn drop(&mut self) {
        if matches!(self.0.try_wait(), Ok(None)) {
            // This fails only when it has ended meanwhile.
            let _ = self.0.kill();
            // Until bwrap has set up the first process of the tent, that one waits for it, and outlives it for ever.
            // Nobody is left to tell when it cannot be found.
            let _ = kill_rest_of_session(Pid::from_child(&self.0));
        }
        let _ = self.0.wait();
    }
}

impl Tent {
    /// Makes the tent, and returns it with the checks of its mounts once its first program waits for the start message.
    fn make(
        list: &List,
        ground: &Ground,
        orders: Option<&Orders>,
        signals: &mut Signals,
    ) -> Result<(Self, Checks), Refusal> {
        loop {
            let (tent, checks) = Self::begin(list, ground, orders)?;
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
                    return Err(Refusal::Bwrap {
                        said: tent.last_words(),
                    });
                }
            }
        }
    }

    /// Starts `bwrap`, and gives it what it needs to make the tent.
    fn begin(
        list: &List,
        ground: &Ground,
        orders: Option<&Orders>,
    ) -> Result<(Self, Checks), Refusal> {
        let failed = |error| Refusal::because("the tent cannot be begun", error);
        let mut plan = Plan::of(list, ground)?;
        let (socket, their_socket) = UnixStream::pair().map_err(failed)?;
        let their_socket = plan.pass(their_socket.into())?;
        let their_orders = orders.map(|orders| orders.pass(&mut plan)).transpose()?;
        let (info, their_info) = io::pipe().map_err(failed)?;
        let their_info = plan.pass(their_info.into())?;
        plan.add(&[b"--info-fd", their_info.as_bytes()]);
        let Finished {
            arguments,
            files,
            checks,
        } = plan.finish()?;
        let (streams, inside) = terminal::open().map_err(failed)?;

        let mut command = Command::new(OsStr::from_bytes(list.bwrap.as_bytes()));
        command
            .args(["--args", &arguments, "--"])
            .args([plan::OWN_FILE, first::WORD, &their_socket])
            .args(their_orders)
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
        Ok((tent, checks))
    }

    /// Makes ready all that carries input and output, and has the first program start the program.
    fn start(&self, start: &Start, signals: &mut Signals) -> Result<Carriers, NotStarted> {
        // All that can fail is done before the program runs.
        let carriers = Carriers::ready()
            .map_err(|error| Refusal::because("input and output cannot be carried", error))?;
        signals.keep_for_program()?;
        self.start_program(start)?;
        Ok(carriers)
    }

    /// Has the first program do what the start message says, and returns when the program runs or orders are taken.
    fn start_program(&self, start: &Start) -> Result<(), NotStarted> {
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
        let name = start
            .program
            .as_ref()
            .map_or(b"the program that takes orders".as_slice(), |program| {
                program.name.as_bytes()
            });
        let name = name.to_vec();
        let refusal = match said {
            Ok(Message::Started) => return Ok(()),
            Ok(Message::NotFound) => Refusal::NotFound { name },
            Ok(Message::NotStarted(number)) => Refusal::NotStarted { name, number },
            Ok(_) => Refusal::new(format!(
                "the first program in the tent did not say whether it started {}",
                escape::text(&name)
            )),
            Err(error)
                if matches!(
                    error.kind(),
                    ErrorKind::UnexpectedEof | ErrorKind::ConnectionReset
                ) =>
            {
                return Err(NotStarted::Ended);
            }
            Err(error) => Refusal::because("the first program in the tent cannot be heard", error),
        };
        Err(refusal.into())
    }

    /// Carries input, output and signals until the tent is gone, and returns how the program ended.
    /// The terminal outside then has the settings that it had.
    /// `first_process` is the first process of the tent, and `watched` is that process opened.
    fn finish(
        mut self,
        carriers: Carriers,
        signals: &mut Signals,
        role: &Role,
        first_process: Pid,
        watched: &OwnedFd,
    ) -> Outcome {
        let (mut terminal, copying) = carriers.carry(self.streams);
        terminal.take();
        let told = match role {
            // The socket ended when the program took over, so nothing can be passed on through it.
            Role::Becomes => signals
                .pass_until_end(watched, &mut terminal, |signal| {
                    rooms::signal_program(first_process, watched, signal);
                })
                .map(|()| None),
            Role::Stays | Role::Serves => signals.follow(&self.socket, &mut terminal),
        };
        let ended = told.and_then(|told| {
            let status = self.bwrap.0.wait()?;
            // `bwrap` can end a moment before the first process does, and with that one all others are gone.
            wait_for_process(watched)?;
            Ok(told.unwrap_or_else(|| code_of(status)))
        });
        match ended {
            Ok(code) => {
                // The program has ended, and this wait only lets this process be stopped while the output is copied.
                let _ = signals.wait_after_end(&copying, &mut terminal);
                Outcome::Ended {
                    code,
                    lost_output: copying.wait().err(),
                }
            }
            Err(error) => {
                drop(self.bwrap);
                // What went wrong first is what the user must see, so an error of this wait is left out.
                let _ = wait_for_process(watched);
                Outcome::Ended {
                    code: KILLED,
                    lost_output: Some(error),
                }
            }
        }
    }

    /// Reports whether `bwrap` or the opened first process has ended, or that process ends within a moment.
    fn has_ended(&mut self, first_process: &OwnedFd) -> bool {
        matches!(self.bwrap.0.try_wait(), Ok(Some(_))) || ends_within(first_process, &ENDING_TIME)
    }

    /// Waits until `bwrap` has ended by itself, and returns what it said, or how it ended when it said nothing.
    fn last_words(mut self) -> Vec<u8> {
        drop(self.socket);
        let ended = self.bwrap.0.wait();
        let said = self.streams.read_errors().unwrap_or_default();
        let said = said.trim_ascii();
        match ended {
            _ if !said.is_empty() => said.to_vec(),
            Ok(status) => format!("it ended with {status}, and gave no reason").into(),
            Err(error) => format!("it cannot be waited for: {error}").into(),
        }
    }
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

/// Reports whether the open process has ended, or ends before the time is over.
fn ends_within(process: &OwnedFd, time: &Timespec) -> bool {
    loop {
        match poll(&mut [PollFd::new(process, PollFlags::IN)], Some(time)) {
            Ok(ready) => return ready > 0,
            Err(Errno::INTR) => {}
            Err(_) => return false,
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
