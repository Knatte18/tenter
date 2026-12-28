//! Copies what is typed in the terminal outside to the program, while the program has that terminal.

use std::fs::File;
use std::io::{self, ErrorKind, Read, Write};
use std::sync::{Condvar, Mutex, MutexGuard};

use rustix::event::{PollFd, PollFlags, poll};
use rustix::fs::{Mode, OFlags, open};
use rustix::io::retry_on_intr;

use super::streams::{CHUNK, write_all};

/// The terminal that a process was started from, under the name that it has for every process.
const OWN_TERMINAL: &str = "/dev/tty";

/// Why the lock of a gate is never poisoned.
const NEVER_PANICS: &str = "nobody panics while holding the gate";

/// Says whether what is typed now is for the program. It is closed at first.
#[derive(Default)]
pub struct Gate {
    is_open: Mutex<bool>,
    opened: Condvar,
}

impl Gate {
    /// Gives the program what is typed from now on.
    pub fn open(&self) {
        *self.lock() = true;
        self.opened.notify_one();
    }

    /// Leaves what is typed from now on to others. Nothing more is read when this returns.
    pub fn close(&self) {
        *self.lock() = false;
    }

    /// Returns whether the gate is open, which cannot change while the answer is held.
    fn lock(&self) -> MutexGuard<'_, bool> {
        self.is_open.lock().expect(NEVER_PANICS)
    }

    /// Returns when the gate is open.
    fn wait_until_open(&self) {
        let is_closed = |is_open: &mut bool| !*is_open;
        drop(
            self.opened
                .wait_while(self.lock(), is_closed)
                .expect(NEVER_PANICS),
        );
    }

    /// Waits until something is typed while the gate is open, and returns how many bytes of it were read.
    /// Reading from `keys` must never wait.
    fn read(&self, mut keys: &File, chunk: &mut [u8]) -> io::Result<usize> {
        loop {
            self.wait_until_open();
            retry_on_intr(|| poll(&mut [PollFd::new(keys, PollFlags::IN)], None))?;
            let is_open = self.lock();
            // The gate can have been closed since, and another program can have read what was there.
            if !*is_open {
                continue;
            }
            match keys.read(chunk) {
                Err(error)
                    if matches!(error.kind(), ErrorKind::WouldBlock | ErrorKind::Interrupted) => {}
                done => return done,
            }
        }
    }
}

/// Copies what is typed while the gate is open, until the input has ended for good or the program takes no more.
pub fn carry(gate: &Gate, mut to_program: impl Write) -> io::Result<()> {
    gate.wait_until_open();
    // Input itself is shared with other processes, which would find it changed if it did not wait here.
    let flags = OFlags::RDONLY | OFlags::NOCTTY | OFlags::NONBLOCK | OFlags::CLOEXEC;
    let keys = File::from(open(OWN_TERMINAL, flags, Mode::empty())?);
    let mut chunk = vec![0; CHUNK];
    loop {
        let count = gate.read(&keys, &mut chunk)?;
        if count == 0 {
            return Ok(());
        }
        write_all(&mut to_program, &chunk[..count])?;
    }
}
