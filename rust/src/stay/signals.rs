//! The signals that `tenter` gets outside the tent, which are meant for the program in it.

use std::ffi::c_int;
use std::fs;
use std::io;
use std::mem;
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::net::UnixStream;
use std::process;
use std::thread;

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::io::Errno;
use signal_hook::consts::{
    SIGCONT, SIGHUP, SIGINT, SIGQUIT, SIGTERM, SIGTSTP, SIGUSR1, SIGUSR2, SIGWINCH,
};
use signal_hook::iterator::backend::SignalDelivery;
use signal_hook::iterator::exfiltrator::SignalOnly;

use super::stop::{stop_alone, stop_group};
use crate::NOT_STARTED;
use crate::first::{Arriving, Message};
use crate::refusal::Refusal;
use crate::terminal::Terminal;

/// The signals that are caught from the start, but for `SIGCONT`.
/// All but `SIGWINCH`, which tells of a new size of the window, are for the program.
const CAUGHT: [c_int; 7] = [SIGINT, SIGTERM, SIGHUP, SIGQUIT, SIGUSR1, SIGUSR2, SIGWINCH];

/// At once, as the longest wait for a file.
const NO_WAIT: Timespec = Timespec {
    tv_sec: 0,
    tv_nsec: 0,
};

/// What `SIGTSTP` and `SIGCONT` have asked of this process since it stopped last.
#[derive(Clone, Copy, PartialEq, Eq)]
enum Asked {
    Nothing,
    ToStop,
    /// `SIGCONT` came after `SIGTSTP`, and before this process had stopped.
    ToGoOnAfterAll,
}

/// The signals for the program, which are caught for as long as this process lives.
/// `SIGTSTP` stops this process by itself until the program is about to start.
pub struct Signals {
    caught: SignalDelivery<UnixStream, SignalOnly>,
    /// Whether this process was started to ignore `SIGTSTP`.
    ignores_stop: bool,
    asked: Asked,
    /// Signals that came while this process was about to stop, and that nobody has acted on yet.
    /// `SIGTSTP` and `SIGCONT` are never among them.
    late: Vec<c_int>,
}

impl Signals {
    /// Catches the signals from now on, but for those that this process was started to ignore.
    pub fn catch() -> io::Result<Self> {
        let ignored = ignored()?;
        let mut wanted: Vec<c_int> = CAUGHT.into();
        wanted.retain(|&signal| !ignored.has(signal));
        // An ignored SIGCONT continues a process all the same.
        wanted.push(SIGCONT);
        let (read, write) = UnixStream::pair()?;
        let caught = SignalDelivery::with_pipe(read, write, SignalOnly, wanted)?;
        Ok(Self {
            caught,
            ignores_stop: ignored.has(SIGTSTP),
            asked: Asked::Nothing,
            late: Vec::new(),
        })
    }

    /// Ends this process with a refusal when a signal comes that would end a program, whatever the process does then,
    /// until it becomes another program. This process can be stopped meanwhile.
    pub fn refuse_start_meanwhile(mut self) -> io::Result<()> {
        // Nothing is ever written on it, so only a signal ends the wait.
        let (silent, open) = UnixStream::pair()?;
        let watcher = thread::Builder::new().spawn(move || {
            let _open = open;
            let refusal = match self.wait_or_end(&silent) {
                Ok(Some(number)) => Refusal::Signal { number },
                Ok(None) => unreachable!("nobody writes to the watcher or closes its other end"),
                Err(error) => Refusal::because("the signals cannot be waited for", error),
            };
            refusal.print();
            process::exit(NOT_STARTED.into());
        });
        watcher.map(drop)
    }

    /// Returns when one of the files can be read, and refuses when a signal that would end a program has come before that.
    pub fn wait_before_start(&mut self, files: &[BorrowedFd]) -> Result<(), Refusal> {
        loop {
            let (caught, readable) = self
                .wait_beside(files)
                .map_err(|error| Refusal::because("the tent cannot be waited for", error))?;
            refuse_an_end(caught)?;
            if readable.contains(&true) {
                return Ok(());
            }
        }
    }

    /// Keeps every signal for the program from now on, and refuses when one that would end it has come already.
    pub fn keep_for_program(&mut self) -> Result<(), Refusal> {
        self.catch_stop()
            .map_err(|error| Refusal::because("the signals cannot be caught", error))?;
        refuse_an_end(self.caught.pending())
    }

    /// Returns when `file` can be read, or with the number of a signal that would end a program when one comes first.
    /// This process can be stopped meanwhile.
    pub fn wait_or_end(&mut self, file: &impl AsFd) -> io::Result<Option<c_int>> {
        self.catch_stop()?;
        loop {
            let (caught, readable) = self.wait_beside(&[file.as_fd()])?;
            let is_stopped = caught.contains(&SIGTSTP);
            if let Some(number) = find_an_end(caught) {
                return Ok(Some(number));
            }
            if is_stopped {
                self.stop_unless_continued()?;
            }
            if readable[0] {
                return Ok(None);
            }
        }
    }

    /// Catches `SIGTSTP` too from now on, unless this process was started to ignore it.
    fn catch_stop(&self) -> io::Result<()> {
        if self.ignores_stop {
            return Ok(());
        }
        self.caught.handle().add_signal(SIGTSTP)
    }

    /// Passes signals on to the first program at the other side of the socket, and stops this process when the program
    /// has stopped. The terminal outside is given back for as long as this process is stopped.
    /// Returns the exit code that the first program tells at the end,
    /// or nothing when it ends without that or the open `bwrap` has ended.
    pub fn follow(
        &mut self,
        socket: &UnixStream,
        bwrap: &impl AsFd,
        terminal: &mut Terminal,
    ) -> io::Result<Option<u8>> {
        let send = |number| {
            // When this fails, the first program has ended, and the program with it.
            let _ = Message::Signal(number).send(socket);
        };
        let mut arriving = Arriving::default();
        loop {
            let (caught, readable) = self.wait_beside(&[socket.as_fd(), bwrap.as_fd()])?;
            for signal in caught {
                pass_on(signal, terminal, send);
            }
            // The socket goes first: at the end both can be read, and the socket holds the exit code.
            if !readable[0] {
                if readable[1] {
                    return Ok(None);
                }
                continue;
            }
            match arriving.read(socket) {
                Ok(Some(Message::Ended(code))) => return Ok(Some(code)),
                Ok(Some(Message::Stopped)) => {
                    self.stop_without_terminal(terminal)?;
                    send(SIGCONT);
                }
                Ok(_) => {}
                Err(_) => return Ok(None),
            }
        }
    }

    /// Returns when `file` can be read, and lets this process be stopped meanwhile.
    /// Any other signal is dropped, since the program it was for has ended.
    pub fn wait_after_end(&mut self, file: &impl AsFd, terminal: &mut Terminal) -> io::Result<()> {
        loop {
            let (caught, readable) = self.wait_beside(&[file.as_fd()])?;
            if caught.contains(&SIGTSTP) {
                self.stop_without_terminal(terminal)?;
            }
            if readable[0] {
                return Ok(());
            }
        }
    }

    /// Gives `send` each signal for a program that no first program follows,
    /// until the open `process` or the open `bwrap` has ended.
    pub fn pass_until_end(
        &mut self,
        process: &impl AsFd,
        bwrap: &impl AsFd,
        terminal: &mut Terminal,
        send: impl Fn(c_int),
    ) -> io::Result<()> {
        loop {
            // An open process can be read when it has ended.
            let (caught, ended) = self.wait_beside(&[process.as_fd(), bwrap.as_fd()])?;
            for signal in caught {
                pass_on(signal, terminal, &send);
            }
            if ended.contains(&true) {
                return Ok(());
            }
        }
    }

    /// Stops this process, without the terminal outside, and returns when it has been continued.
    fn stop_without_terminal(&mut self, terminal: &mut Terminal) -> io::Result<()> {
        // With changed settings, the key Ctrl-Z stopped nobody outside.
        if terminal.give_back() {
            stop_group()?;
            self.asked = Asked::Nothing;
        } else {
            self.stop_unless_continued()?;
        }
        terminal.take();
        Ok(())
    }

    /// Stops this process alone, unless `SIGCONT` has come after the `SIGTSTP` that asked for it.
    /// Returns when the process has been continued.
    fn stop_unless_continued(&mut self) -> io::Result<()> {
        stop_alone(|| {
            let caught = self.take_caught().into_iter();
            // The stop, or going on after all, answers both of these.
            let late = caught.filter(|signal| !matches!(*signal, SIGTSTP | SIGCONT));
            self.late.extend(late);
            self.asked == Asked::ToGoOnAfterAll
        })?;
        self.asked = Asked::Nothing;
        Ok(())
    }

    /// Returns the signals that have come and were not returned before, and notes what they ask of this process.
    fn take_caught(&mut self) -> Vec<c_int> {
        let mut caught: Vec<c_int> = self.caught.pending().collect();
        // The library loses the order the signals came in. A program that goes on by mistake can be stopped again,
        // while one that stays stopped looks hung, so SIGCONT goes last.
        caught.sort_by_key(|&signal| signal == SIGCONT);
        if caught.contains(&SIGTSTP) {
            self.asked = Asked::ToStop;
        }
        if caught.contains(&SIGCONT) && self.asked == Asked::ToStop {
            self.asked = Asked::ToGoOnAfterAll;
        }
        caught
    }

    /// Waits until a signal has come or one of the files can be read.
    /// Returns the signals, and for each file, in their order, whether it can be read.
    fn wait_beside(&mut self, files: &[BorrowedFd]) -> io::Result<(Vec<c_int>, Vec<bool>)> {
        let mut watched = vec![PollFd::new(self.caught.get_read(), PollFlags::IN)];
        let files = files.iter();
        watched.extend(files.map(|&file| PollFd::from_borrowed_fd(file, PollFlags::IN)));
        let longest = (!self.late.is_empty()).then_some(&NO_WAIT);
        loop {
            match poll(&mut watched, longest) {
                Ok(_) => break,
                Err(Errno::INTR) => {}
                Err(error) => return Err(error.into()),
            }
        }
        let readable = watched[1..]
            .iter()
            .map(|file| !file.revents().is_empty())
            .collect();
        let mut caught = mem::take(&mut self.late);
        caught.extend(self.take_caught());
        Ok((caught, readable))
    }
}

/// Refuses to start the program when one of the signals would have ended it.
fn refuse_an_end(caught: impl IntoIterator<Item = c_int>) -> Result<(), Refusal> {
    match find_an_end(caught) {
        Some(number) => Err(Refusal::Signal { number }),
        None => Ok(()),
    }
}

/// Returns the first of the signals that would end a program.
fn find_an_end(caught: impl IntoIterator<Item = c_int>) -> Option<c_int> {
    caught
        .into_iter()
        .find(|signal| !matches!(*signal, SIGTSTP | SIGCONT | SIGWINCH))
}

/// Gives `send` a signal that is for the program, and what the program needs to act on it.
/// The program's terminal follows a new size of the window, and is taken again when this process has been continued.
fn pass_on(signal: c_int, terminal: &mut Terminal, send: impl Fn(c_int)) {
    match signal {
        SIGWINCH => {
            terminal.follow_size();
            return;
        }
        SIGCONT => terminal.take(),
        _ => {}
    }
    send(signal);
    if signal == SIGHUP {
        // A process that is stopped acts on no hangup.
        send(SIGCONT);
    }
}

/// The signals that a process ignores, as a number where signal 1 is the lowest bit.
pub struct Ignored(u64);

impl Ignored {
    /// Reports whether the signal is among them.
    pub fn has(&self, signal: c_int) -> bool {
        self.0 & (1 << (signal - 1)) != 0
    }
}

/// Returns the signals that this process ignores.
pub fn ignored() -> io::Result<Ignored> {
    let status = fs::read_to_string("/proc/self/status")?;
    status
        .lines()
        .find_map(|line| line.strip_prefix("SigIgn:"))
        .and_then(|signals| u64::from_str_radix(signals.trim(), 16).ok())
        .map(Ignored)
        .ok_or_else(|| io::ErrorKind::InvalidData.into())
}
