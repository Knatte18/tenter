//! Runs a tent from a terminal whose keys and window the test controls.

mod lists;
mod tents;

use std::fs::File;
use std::io::{Read, Write};
use std::os::fd::OwnedFd;
use std::process::Command;

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::pty::{OpenptFlags, ioctl_tiocgptpeer, openpt, unlockpt};
use rustix::termios::{Winsize, tcgetattr, tcsetwinsize};

use lists::raw;
use tents::{Project, USUAL_LIMITS};

/// How long a program gets to write what the test waits for.
const PATIENCE: Timespec = Timespec {
    tv_sec: 30,
    tv_nsec: 0,
};

/// A terminal, of which the test has both sides.
struct Window {
    outer: File,
    /// The side for programs.
    inner: OwnedFd,
    /// What programs have written and the test has not waited for yet.
    written: String,
}

impl Window {
    /// Opens a terminal with a window of the size.
    fn open(rows: u16, columns: u16) -> Self {
        let flags = OpenptFlags::RDWR | OpenptFlags::NOCTTY | OpenptFlags::CLOEXEC;
        let outer = openpt(flags).unwrap();
        unlockpt(&outer).unwrap();
        let inner = ioctl_tiocgptpeer(&outer, flags).unwrap();
        let window = Self {
            outer: outer.into(),
            inner,
            written: String::new(),
        };
        window.set_size(rows, columns);
        window
    }

    /// Gives the window another size.
    fn set_size(&self, rows: u16, columns: u16) {
        let size = Winsize {
            ws_row: rows,
            ws_col: columns,
            ws_xpixel: 0,
            ws_ypixel: 0,
        };
        tcsetwinsize(&self.inner, size).unwrap();
    }

    /// Presses the keys of the text.
    fn press(&mut self, keys: &str) {
        self.outer.write_all(keys.as_bytes()).unwrap();
    }

    /// Waits until programs have written the text, after what was waited for last.
    fn wait_for(&mut self, text: &str) {
        loop {
            if let Some(at) = self.written.find(text) {
                self.written.drain(..at + text.len());
                return;
            }
            let mut watched = [PollFd::new(&self.outer, PollFlags::IN)];
            let ready = poll(&mut watched, Some(&PATIENCE)).unwrap();
            assert_eq!(ready, 1, "{:?} was written and not {text:?}", self.written);
            let mut chunk = [0; 4096];
            let count = self.outer.read(&mut chunk).unwrap();
            self.written
                .push_str(&String::from_utf8_lossy(&chunk[..count]));
        }
    }
}

#[test]
fn a_program_has_a_terminal_of_its_own_and_goes_on_when_nobody_could_continue_it() {
    let project = Project::new("terminal");
    let mut list = project.list(
        r"trap 'stty size' WINCH
        trap 'echo interrupted $((1+1))' INT
        trap 'echo went on $((1+1))' CONT
        stty size
        while :; do
            # A signal right before the read is seen only when the read ends.
            read -r -t 0.1 line || continue
            test $line != end || exit 3
        done",
    );
    list["program"]["name"] = raw("bash");
    let mut window = Window::open(40, 100);
    let settings = |window: &Window| {
        let all = tcgetattr(&window.inner).unwrap();
        (
            all.input_modes,
            all.output_modes,
            all.control_modes,
            all.local_modes,
        )
    };
    let before = settings(&window);

    let command = project.tent(&list, USUAL_LIMITS);
    // In a session of its own, no shell could continue tenter-tent.
    let mut tent = Command::new("setsid")
        .arg("--ctty")
        .arg(command.get_program())
        .args(command.get_args())
        .stdin(window.inner.try_clone().unwrap())
        .stdout(window.inner.try_clone().unwrap())
        .stderr(window.inner.try_clone().unwrap())
        .spawn()
        .unwrap();
    window.wait_for("40 100");
    window.set_size(50, 120);
    window.wait_for("50 120");
    assert_ne!(settings(&window), before, "the terminal was not taken");
    window.press("\x03");
    window.wait_for("interrupted 2");
    window.press("\x1a");
    window.wait_for("went on 2");
    window.press("end\r");
    assert_eq!(tent.wait().unwrap().code(), Some(3));
    assert_eq!(settings(&window), before);
}
