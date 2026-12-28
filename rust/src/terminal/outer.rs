//! The terminal that this process was started from, and a new one that looks like it.

use std::fs::File;
use std::io;
use std::os::fd::{AsFd, OwnedFd};

use rustix::fs::{OFlags, fcntl_setfl};
use rustix::process::getpgrp;
use rustix::pty::{OpenptFlags, ioctl_tiocgptpeer, openpt, unlockpt};
use rustix::termios::{
    OptionalActions, Termios, isatty, tcgetattr, tcgetpgrp, tcgetwinsize, tcsetattr, tcsetwinsize,
};

/// Which of this process's input, output and errors are a terminal.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Outer {
    /// Input is none, whatever the others are.
    NoInput,
    /// Input is one, and output is none.
    InputOnly,
    /// Input and output are, and errors are none.
    NoErrors,
    All,
}

impl Outer {
    /// Finds out which of the three are a terminal.
    pub fn look() -> Self {
        if !isatty(io::stdin()) {
            Self::NoInput
        } else if !isatty(io::stdout()) {
            Self::InputOnly
        } else if !isatty(io::stderr()) {
            Self::NoErrors
        } else {
            Self::All
        }
    }

    /// Reports whether input is a terminal.
    pub fn has_input(self) -> bool {
        self != Self::NoInput
    }

    /// Reports whether input and output are terminals, so that the program gets one of its own.
    pub fn has_output(self) -> bool {
        matches!(self, Self::NoErrors | Self::All)
    }
}

/// Reports whether this process is in the group that the terminal at input belongs to now.
/// The kernel stops any other process that reads or changes the terminal.
pub fn is_in_foreground() -> bool {
    tcgetpgrp(io::stdin()).is_ok_and(|group| group == getpgrp())
}

/// Has the terminal at input hand on every key at once and as it is, and returns the settings that it had.
pub fn hand_on_every_key() -> io::Result<Termios> {
    let before = tcgetattr(io::stdin())?;
    let mut raw = before.clone();
    raw.make_raw();
    set_settings(&raw)?;
    Ok(before)
}

/// Gives the terminal at input the settings.
pub fn set_settings(settings: &Termios) -> io::Result<()> {
    Ok(tcsetattr(io::stdin(), OptionalActions::Now, settings)?)
}

/// Gives another terminal the window size of the one at output.
pub fn copy_size(to: impl AsFd) -> io::Result<()> {
    Ok(tcsetwinsize(to, tcgetwinsize(io::stdout())?)?)
}

/// Opens a new terminal that looks like the one outside, and returns the side that stays here and the program's.
/// Reading and writing at the side that stays here never wait.
pub fn open_inner() -> io::Result<(File, OwnedFd)> {
    let flags = OpenptFlags::RDWR | OpenptFlags::NOCTTY | OpenptFlags::CLOEXEC;
    let ours = openpt(flags)?;
    fcntl_setfl(&ours, OFlags::NONBLOCK)?;
    unlockpt(&ours)?;
    let theirs = ioctl_tiocgptpeer(&ours, flags)?;
    // In the background, the settings outside are those of another program. The size is the window's.
    if is_in_foreground() {
        tcsetattr(&theirs, OptionalActions::Now, &tcgetattr(io::stdin())?)?;
    }
    copy_size(&theirs)?;
    Ok((ours.into(), theirs))
}
