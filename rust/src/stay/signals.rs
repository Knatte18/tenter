//! The signals that `tenter-tent` gets outside the tent, which are meant for the program in it.

use std::ffi::c_int;
use std::fs;
use std::io;
use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};

use rustix::event::{PollFd, PollFlags, poll};
use rustix::io::Errno;
use signal_hook::consts::{
    SIGCONT, SIGHUP, SIGINT, SIGQUIT, SIGSTOP, SIGTERM, SIGTSTP, SIGUSR1, SIGUSR2,
};
use signal_hook::flag;
use signal_hook::iterator::backend::SignalDelivery;
use signal_hook::iterator::exfiltrator::SignalOnly;
use signal_hook::low_level::{raise, signal_name};

use crate::first::{Arriving, Message};
use crate::refusal::Refusal;

/// The signals that are for the program, but for `SIGCONT`.
const PASSED_ON: [c_int; 7] = [SIGINT, SIGTERM, SIGHUP, SIGQUIT, SIGUSR1, SIGUSR2, SIGTSTP];

/// The signals for the program, which are caught for as long as this process lives.
pub struct Signals {
    caught: SignalDelivery<UnixStream, SignalOnly>,
    /// Set while no program runs that could be stopped, so that a `SIGTSTP` stops this process at once.
    stops_at_once: Arc<AtomicBool>,
}

impl Signals {
    /// Catches the signals from now on, but for those that this process was started to ignore.
    pub fn catch() -> io::Result<Self> {
        let ignored = ignored()?;
        let mut wanted: Vec<c_int> = PASSED_ON.into();
        wanted.retain(|signal| ignored & (1 << (signal - 1)) == 0);
        let stops_at_once = Arc::new(AtomicBool::new(true));
        if wanted.contains(&SIGTSTP) {
            flag::register_conditional_default(SIGTSTP, Arc::clone(&stops_at_once))?;
        }
        // An ignored SIGCONT continues a process all the same.
        wanted.push(SIGCONT);
        let (read, write) = UnixStream::pair()?;
        let caught = SignalDelivery::with_pipe(read, write, SignalOnly, wanted)?;
        Ok(Self {
            caught,
            stops_at_once,
        })
    }

    /// Returns when `file` can be read, and refuses when a signal that would end a program has come before that.
    pub fn wait_before_start(&mut self, file: &impl AsFd) -> Result<(), Refusal> {
        loop {
            let (caught, is_readable) = self
                .wait_beside(file)
                .map_err(|error| Refusal::because("the tent cannot be waited for", error))?;
            refuse_an_end(caught)?;
            if is_readable {
                return Ok(());
            }
        }
    }

    /// Keeps every signal for the program from now on, and refuses when one that would end it has come already.
    pub fn keep_for_program(&mut self) -> Result<(), Refusal> {
        self.stops_at_once.store(false, Ordering::SeqCst);
        refuse_an_end(self.caught.pending())
    }

    /// Passes signals on to the first program at the other side of the socket, and stops this process when the program
    /// has stopped. Returns the exit code that the first program tells at the end, or nothing when it ends without that.
    pub fn follow(&mut self, socket: &UnixStream) -> io::Result<Option<u8>> {
        let mut arriving = Arriving::default();
        let code = loop {
            let (caught, is_readable) = self.wait_beside(socket)?;
            for signal in caught {
                pass_on(signal, socket);
            }
            if !is_readable {
                continue;
            }
            match arriving.read(socket) {
                Ok(Some(Message::Ended(code))) => break Some(code),
                // The SIGCONT that ends this is caught, and continues the program too.
                Ok(Some(Message::Stopped)) => raise(SIGSTOP)?,
                Ok(_) => {}
                Err(_) => break None,
            }
        };
        self.stops_at_once.store(true, Ordering::SeqCst);
        Ok(code)
    }

    /// Waits until a signal has come or `file` can be read. Returns the signals, and whether the file can be read.
    fn wait_beside(&mut self, file: &impl AsFd) -> io::Result<(Vec<c_int>, bool)> {
        let mut watched = [
            PollFd::new(self.caught.get_read(), PollFlags::IN),
            PollFd::new(file, PollFlags::IN),
        ];
        loop {
            match poll(&mut watched, None) {
                Ok(_) => break,
                Err(Errno::INTR) => {}
                Err(error) => return Err(error.into()),
            }
        }
        let is_readable = !watched[1].revents().is_empty();
        let mut caught: Vec<c_int> = self.caught.pending().collect();
        // The library loses the order the signals came in. A program that goes on by mistake can be stopped again,
        // while one that stays stopped looks hung, so SIGCONT goes last.
        caught.sort_by_key(|&signal| signal == SIGCONT);
        Ok((caught, is_readable))
    }
}

/// Refuses to start the program when one of the signals would have ended it.
fn refuse_an_end(caught: impl IntoIterator<Item = c_int>) -> Result<(), Refusal> {
    let ending = caught
        .into_iter()
        .find(|signal| !matches!(*signal, SIGTSTP | SIGCONT));
    let Some(signal) = ending else {
        return Ok(());
    };
    let name = signal_name(signal).expect("every signal that is caught has a name");
    Err(Refusal::new(format!(
        "the program was not started, since a signal came first: {name}"
    )))
}

/// Has the first program at the other side of the socket signal the program.
fn pass_on(signal: c_int, socket: &UnixStream) {
    // When this fails, the first program has ended, and the program with it.
    let _ = Message::Signal(signal).send(socket);
    if signal == SIGHUP {
        // A process that is stopped acts on no hangup.
        let _ = Message::Signal(SIGCONT).send(socket);
    }
}

/// Returns the signals that this process ignores, as a number where signal 1 is the lowest bit.
fn ignored() -> io::Result<u64> {
    let status = fs::read_to_string("/proc/self/status")?;
    status
        .lines()
        .find_map(|line| line.strip_prefix("SigIgn:"))
        .and_then(|signals| u64::from_str_radix(signals.trim(), 16).ok())
        .ok_or_else(|| io::ErrorKind::InvalidData.into())
}
