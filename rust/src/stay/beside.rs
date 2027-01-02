//! What the first program does in the tent when it stays: it starts the program beside itself, and follows it to its end.

use std::io;
use std::os::unix::net::UnixStream;
use std::os::unix::process::{CommandExt, ExitStatusExt};
use std::process::{Child, Command, ExitStatus};
use std::sync::Arc;
use std::sync::atomic::AtomicBool;
use std::sync::mpsc::{self, Sender};
use std::thread::{self, JoinHandle};

use rustix::io::Errno;
use rustix::process::{Pid, Signal, WaitOptions, kill_process_group, setsid, waitpid};
use signal_hook::consts::SIGHUP;
use signal_hook::flag;

use super::{OwnScore, relay, signals};
use crate::first::{self, Message, Start};
use crate::{kernel, limit, tent, terminal};

/// Starts the program and the relays, tells the other side of the socket when the program stops, goes on and ends,
/// and returns its exit code, or 128 and the number of the signal that ended it.
/// Signals that come on the socket go to the program's process group.
/// `own_score` is that of this process, and is used only when the start message asks for a higher one for the program.
/// The message says why the program was not started.
pub fn run(
    start: &Start,
    socket: &UnixStream,
    own_score: io::Result<OwnScore>,
) -> Result<u8, Message> {
    let mut command = first::command(start)?;
    // Making the thread can fail, and a program that has run must not be reported as never started.
    let (group, passing) = pass_signals(socket).map_err(|error| Message::not_started(&error))?;
    let program = begin(start, || match start.raised_score {
        // When this process is ended, the whole tent ends with it, so everything else goes first.
        Some(more) => own_score?.raise_while(more, || start_program(&mut command)),
        None => start_program(&mut command),
    })
    .map_err(|error| Message::not_started(&error))?;
    let program = Pid::from_child(&program);
    group
        .send(program)
        .expect("the thread waits for the group as long as this end is open");
    Message::Started
        .send(socket)
        .map_err(|error| Message::not_started(&error))?;
    let code = follow(program, socket).map_err(|error| Message::not_started(&error.into()))?;
    // When this fails, the maker of the tent is gone, and the tent ends too.
    let _ = Message::Ended(code).send(socket);
    if start.raised_score.is_some() {
        // What the kernel counted is gone with the last process of the tent, so this one stays until that is read.
        let _ = passing.join();
    }
    Ok(code)
}

/// Makes this process ready to stay, and calls `spawn`, which finds the relays listening and the program's own limit
/// on open files.
fn begin<T>(start: &Start, spawn: impl FnOnce() -> io::Result<T>) -> io::Result<T> {
    // The kernel stops a process group only when a member has a parent in another group of the same session.
    setsid()?;
    relay::start(&start.relays)?;
    limit::set_soft(start.open_files)?;
    let spawned = spawn()?;
    limit::raise_to(relay::OPEN_FILES)?;
    Ok(spawned)
}

/// Starts the program in a process group of its own, and in the foreground when input is a terminal, which this session
/// then gets. This process must lead its session, and lives through a hangup from now on.
fn start_program(command: &mut Command) -> io::Result<Child> {
    // The kernel hangs up the leader of a session whose terminal is gone, and the program decides what a hangup means.
    // The program would inherit an ignored signal, but not a caught one.
    if !signals::ignored()?.has(SIGHUP) {
        flag::register(SIGHUP, Arc::new(AtomicBool::new(false)))?;
    }
    if terminal::claim()? {
        kernel::start_in_foreground(command)
    } else {
        command.process_group(0).spawn()
    }
}

/// Starts a thread that sends each signal that comes on the socket to a process group,
/// until the socket ends or says to go on.
/// The group is the one sent on the returned channel, and the thread ends when the channel closes without one.
fn pass_signals(socket: &UnixStream) -> io::Result<(Sender<Pid>, JoinHandle<()>)> {
    let socket = socket.try_clone()?;
    let (sender, receiver) = mpsc::channel();
    let passing = thread::Builder::new().spawn(move || {
        let Ok(group) = receiver.recv() else {
            return;
        };
        while let Ok(message) = Message::read(&socket) {
            match message {
                Message::GoOn => return,
                Message::Signal(number) => {
                    if let Some(signal) = Signal::from_named_raw(number) {
                        // This fails only when the group is gone.
                        let _ = kill_process_group(group, signal);
                    }
                }
                _ => {}
            }
        }
    })?;
    Ok((sender, passing))
}

/// Waits until the program has ended, and returns its exit code. It tells each time that the program stops or goes on.
fn follow(program: Pid, socket: &UnixStream) -> Result<u8, Errno> {
    loop {
        let status = match waitpid(
            Some(program),
            WaitOptions::UNTRACED | WaitOptions::CONTINUED,
        ) {
            Ok(Some((_, status))) => ExitStatus::from_raw(status.as_raw()),
            Ok(None) | Err(Errno::INTR) => continue,
            Err(error) => return Err(error),
        };
        let message = if status.stopped_signal().is_some() {
            Message::Stopped
        } else if status.continued() {
            Message::Continued
        } else {
            return Ok(tent::code_of(status));
        };
        // When this fails, the maker of the tent is gone, and the tent ends too.
        let _ = message.send(socket);
    }
}
