//! What a tent's program reads and writes through, so that it never holds a file from outside:
//! a terminal of its own when this process was started from one, and pipes otherwise.
//!
//! The terminal outside can be taken for the program and given back, any number of times.
//! No field of the list asks for a terminal, so there is nothing here to refuse.

mod keys;
mod outer;
mod screen;
mod streams;

use std::io;
use std::sync::{Arc, Weak};

use rustix::io::Errno;
use rustix::process::ioctl_tiocsctty;
use rustix::termios::Termios;

use keys::Gate;
use outer::Outer;
use screen::Screen;
pub use streams::{CHUNK, Carriers, Outside, copy, open, write_all};

/// The terminal outside, which the program has from `take` until `give_back`.
/// It is given back when this is dropped. Without such a terminal, nothing here does anything.
pub struct Terminal {
    outer: Outer,
    gate: Arc<Gate>,
    /// Leads to the program's own terminal for as long as that is copied from, when it has one.
    screen: Weak<Screen>,
    /// The settings that the terminal outside had, while this process has changed them.
    before: Option<Termios>,
}

impl Terminal {
    /// Lets the program have the terminal outside, when this process is in the foreground there.
    /// It must be called again when this process has been continued, since either can have changed.
    pub fn take(&mut self) {
        if !self.outer.has_input() {
            return;
        }
        self.gate.close();
        if !outer::is_in_foreground() {
            // Whoever has the terminal now has given it settings of its own.
            self.before = None;
            return;
        }
        if self.outer.has_output() {
            // This fails only when the terminal is gone, and then there is nothing to take.
            if let Ok(before) = outer::hand_on_every_key() {
                self.before.get_or_insert(before);
            }
            self.follow_size();
        }
        self.gate.open();
    }

    /// Leaves what is typed to others, and gives the terminal outside the settings that it had when it was taken.
    /// What the program has written to its own terminal is copied first.
    /// Returns whether the settings had been changed, so that no key made a signal outside.
    pub fn give_back(&mut self) -> bool {
        self.gate.close();
        let Some(before) = self.before.take() else {
            return false;
        };
        if let Some(screen) = self.screen.upgrade() {
            screen.copy_what_waits();
        }
        if outer::is_in_foreground() {
            // This fails only when the terminal is gone.
            let _ = outer::set_settings(&before);
        }
        true
    }

    /// Gives the program's terminal the size of the window outside, when the program has the terminal outside.
    pub fn follow_size(&self) {
        if self.before.is_some()
            && let Some(screen) = self.screen.upgrade()
        {
            // This fails only when one of the terminals is gone.
            let _ = outer::copy_size(screen.terminal());
        }
    }
}

impl Drop for Terminal {
    fn drop(&mut self) {
        self.give_back();
    }
}

/// Makes a terminal at input the one of this session, which this process must lead. Returns whether there is one.
pub fn claim() -> io::Result<bool> {
    match ioctl_tiocsctty(io::stdin()) {
        Ok(()) => Ok(true),
        Err(Errno::NOTTY) => Ok(false),
        Err(error) => Err(error.into()),
    }
}
