//! A tent, seen from outside: `bwrap` makes it, and this process waits for it and ends it.

mod ground;
pub(crate) mod group;
pub(crate) mod open;
mod plan;

use std::ffi::OsStr;
use std::io::{self, ErrorKind, PipeReader};
use std::os::fd::{AsFd, OwnedFd};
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
use crate::ending::{Outcome, says_killed, write_first_process};
use crate::filter::Made;
use crate::first::{self, Message, Role, Start};
use crate::list::{FullPath, List};
use crate::places::{self, Checks};
use crate::refusal::Refusal;
use crate::rooms::Orders;
use crate::stay::Signals;
use crate::terminal::{self, Carriers, Outside};
use crate::{escape, kernel, limit, rooms, stay};
use ground::Ground;
use group::{Group, Limit};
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
    let limit = Limit::of(&list)?;
    let (tent, checks) = Tent::make(
        &list,
        &ground,
        orders.as_ref(),
        limit.as_ref(),
        &mut signals,
    )?;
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
        raised_score: limit.as_ref().map(Limit::raised_score),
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
    tent: Tent,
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

/// The time for a look at how things are now.
const NO_TIME: Timespec = Timespec {
    tv_sec: 0,
    tv_nsec: 0,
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
    /// The group that limits the memory of the tent, once it is checked. A tent without a limit has none.
    group: Option<Group>,
}

/// The `bwrap` that was started, or what becomes it in the group of a limited tent.
/// It leads a session of its own, and is killed with the tent when this is dropped.
struct Bwrap {
    process: Child,
    /// That process opened, which can be read once it has ended.
    watched: OwnedFd,
    /// Whether its end was taken note of, after which another process can have its number.
    is_waited_for: bool,
}

impl Bwrap {
    /// Watches the process, which must lead a session of its own. It is killed when it cannot be watched.
    fn watch(mut process: Child) -> io::Result<Self> {
        match pidfd_open(Pid::from_child(&process), PidfdFlags::empty()) {
            Ok(watched) => Ok(Self {
                process,
                watched,
                is_waited_for: false,
            }),
            Err(error) => {
                kill_session(&mut process);
                Err(error.into())
            }
        }
    }

    /// Reports whether it has ended, also when something else killed it.
    fn has_ended(&self) -> bool {
        ends_within(&self.watched, &NO_TIME)
    }

    /// Waits until it has ended by itself, and returns how.
    fn wait(&mut self) -> io::Result<ExitStatus> {
        let status = self.process.wait()?;
        self.is_waited_for = true;
        Ok(status)
    }

    /// Waits until it has ended by itself, kills what is left of its session, and returns how it ended.
    fn wait_and_kill_rest(&mut self) -> io::Result<ExitStatus> {
        // Nobody is left to tell when the rest cannot be found.
        let _ = kill_rest_of_session(Pid::from_child(&self.process));
        self.wait()
    }
}

impl Drop for Bwrap {
    fn drop(&mut self) {
        if !self.is_waited_for {
            kill_session(&mut self.process);
        }
    }
}

/// Kills the process and the rest of the session that it leads, and waits for the end of the process.
/// Nobody may have waited for it before.
fn kill_session(leader: &mut Child) {
    // This fails only when it has ended meanwhile.
    let _ = leader.kill();
    // The first process of a tent asks to end with bwrap only once the tent is set up, and outlives it until then.
    // Nobody is left to tell when it cannot be found.
    let _ = kill_rest_of_session(Pid::from_child(leader));
    let _ = leader.wait();
}

impl Tent {
    /// Makes the tent, and returns it with the checks of its mounts once its first program waits for the start message.
    fn make(
        list: &List,
        ground: &Ground,
        orders: Option<&Orders>,
        limit: Option<&Limit>,
        signals: &mut Signals,
    ) -> Result<(Self, Checks), Refusal> {
        loop {
            let (mut tent, checks) = Self::begin(list, ground, orders, limit)?;
            if let Some(limit) = limit {
                tent = tent.check_group(limit, signals)?;
            }
            signals.wait_before_start(&[tent.socket.as_fd(), tent.bwrap.watched.as_fd()])?;
            // A first program can get ready although bwrap was killed, and nothing would then end the tent with this process.
            let said = if tent.bwrap.has_ended() {
                Err(ErrorKind::UnexpectedEof.into())
            } else {
                Message::read(&tent.socket)
            };
            match said {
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

    /// Waits until the tent's group is there, has `bwrap` started once it has the limit, and refuses when it has not.
    fn check_group(mut self, limit: &Limit, signals: &mut Signals) -> Result<Self, Refusal> {
        signals.wait_before_start(&[self.socket.as_fd(), self.bwrap.watched.as_fd()])?;
        if !matches!(Message::read(&self.socket), Ok(Message::Grouped)) {
            let said = self.last_words();
            return Err(if says_killed(&said) {
                Refusal::EndedEarly { said }
            } else {
                group::refuse(&escape::readable(&said))
            });
        }
        self.group = Some(limit.check(Pid::from_child(&self.bwrap.process))?);
        // When this fails, the process has ended, which the wait for the first program sees.
        let _ = Message::GoOn.send(&self.socket);
        Ok(self)
    }

    /// Starts `bwrap`, and gives it what it needs to make the tent.
    /// With a limit it is started in a group of its own, and only once that group is checked.
    fn begin(
        list: &List,
        ground: &Ground,
        orders: Option<&Orders>,
        limit: Option<&Limit>,
    ) -> Result<(Self, Checks), Refusal> {
        let failed = |error| Refusal::because("the tent cannot be begun", error);
        let mut plan = Plan::of(list, ground)?;
        let (socket, their_socket) = UnixStream::pair().map_err(failed)?;
        let their_socket = plan.pass(their_socket.into())?;
        let their_orders = orders.map(|orders| orders.pass(&mut plan)).transpose()?;
        let (info, their_info) = io::pipe().map_err(failed)?;
        let their_info = plan.pass(their_info.into())?;
        plan.add(&[b"--info-fd", their_info.as_bytes()]);
        let bwrap = OsStr::from_bytes(list.bwrap.as_bytes());
        let (mut command, started) = match limit {
            Some(limit) => {
                let own_file = plan.pass(open::own_file()?)?;
                let command = limit.command(&own_file, &their_socket, bwrap);
                (command, "systemd-run")
            }
            None => {
                let mut command = Command::new(bwrap);
                command.env_clear();
                (command, "bwrap")
            }
        };
        let Finished {
            arguments,
            files,
            checks,
        } = plan.finish(list)?;
        let (streams, inside) = terminal::open().map_err(failed)?;

        command
            .args(["--args", &arguments, "--"])
            .args([plan::OWN_FILE, first::WORD, &their_socket])
            .args(their_orders)
            .current_dir("/")
            .stdin(inside.input)
            .stdout(inside.output)
            .stderr(inside.errors);
        // The kernel would store a core dump, or have a program store it, outside the tent.
        // The limit is set before bwrap starts, since bwrap stays in the tent as its first process.
        let bwrap = kernel::start_with_files(command, &files, limit::allow_no_core_dumps)
            .map_err(|error| Refusal::because(&format!("{started} cannot be started"), error))?;
        // The end of the tent is seen only when nobody outside holds its ends too.
        drop(files);
        let bwrap = Bwrap::watch(bwrap)
            .map_err(|error| Refusal::because("bwrap cannot be watched", error))?;
        let tent = Self {
            bwrap,
            streams,
            socket,
            info,
            group: None,
        };
        Ok((tent, checks))
    }

    /// Makes ready all that carries input and output, and has the first program start the program.
    fn start(&self, start: &Start, signals: &mut Signals) -> Result<Carriers, NotStarted> {
        // All that can fail is done before the program runs.
        let carriers = Carriers::ready()
            .map_err(|error| Refusal::because("input and output cannot be carried", error))?;
        signals.keep_for_program()?;
        // The first process may not have asked yet to end with bwrap when that was killed.
        if self.bwrap.has_ended() {
            return Err(NotStarted::Ended);
        }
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
                .pass_until_end(watched, &self.bwrap.watched, &mut terminal, |signal| {
                    rooms::signal_program(first_process, watched, signal);
                })
                .map(|()| None),
            Role::Stays | Role::Serves => {
                signals.follow(&self.socket, &self.bwrap.watched, &mut terminal)
            }
        };
        // The count is gone with the group, which ends with the last process in it.
        let met_limit = self.group.as_ref().and_then(Group::met_limit);
        if self.group.is_some() {
            // When this fails, the first program has ended, and waits for nothing.
            let _ = Message::GoOn.send(&self.socket);
        }
        let ended = told.and_then(|told| {
            // With no exit code told, bwrap may have been killed before the first process asked to end with it,
            // and nothing else would then end that process.
            let status = match told {
                Some(_) => self.bwrap.wait()?,
                None => self.bwrap.wait_and_kill_rest()?,
            };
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
                    met_limit,
                }
            }
            Err(error) => {
                drop(self.bwrap);
                // What went wrong first is what the user must see, so an error of this wait is left out.
                let _ = wait_for_process(watched);
                Outcome::Ended {
                    code: KILLED,
                    lost_output: Some(error),
                    met_limit,
                }
            }
        }
    }

    /// Reports whether `bwrap` or the opened first process has ended, or that process ends within a moment.
    fn has_ended(&self, first_process: &OwnedFd) -> bool {
        self.bwrap.has_ended() || ends_within(first_process, &ENDING_TIME)
    }

    /// Waits until `bwrap` has ended by itself, and returns what it said, or how it ended when it said nothing.
    /// What is left of the tent is killed.
    fn last_words(mut self) -> Vec<u8> {
        drop(self.socket);
        // What is left could hold the errors open for ever.
        let ended = self.bwrap.wait_and_kill_rest();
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
