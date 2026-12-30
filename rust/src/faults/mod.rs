//! Tells what goes wrong in the processes that a camp has in the background, in the file of faults in `.tenter`,
//! puts what failed with a path in words, and catches panics.

use std::any::Any;
use std::cell::Cell;
use std::fmt::Display;
use std::io::{self, Write};
use std::os::unix::ffi::OsStrExt;
use std::panic::{self, AssertUnwindSafe};
use std::path::{Path, PathBuf};
use std::process;
use std::sync::Arc;
use std::thread::{self, JoinHandle};

use jiff::Timestamp;

use crate::escape;
use crate::records_folder::RecordsFolder;

/// The name of the file in `.tenter`.
const FILE: &str = "faults";

/// What each line after the first of a fault begins with, and what a tab at the start of a line becomes.
const INDENT: &str = "    ";

/// The exit code of a daemon that ends by itself.
pub(crate) const EXIT_FAILED: u8 = 1;

/// The file of faults of one camp.
pub(crate) struct Faults {
    records: RecordsFolder,
    /// What the user knows this process by.
    process: &'static str,
}

impl Faults {
    /// Returns the file in the `.tenter` folder with the path, which need not exist.
    /// `process` is what the user knows this process by, as in `the camp daemon`.
    pub fn new(records: PathBuf, process: &'static str) -> Self {
        Self {
            records: RecordsFolder { path: records },
            process,
        }
    }

    /// Adds the words to the file, with the time. Only the first line of a fault begins at the edge.
    /// The words must hold no key, no header and no output of a program, and need not be safe to print.
    /// When something else than an ordinary file has the name, nothing is written.
    pub fn write(&self, words: &[u8]) {
        // There is no other place to say it, and the daemon goes on without the file.
        let Ok(mut file) = self.records.open_to_add(FILE) else {
            return;
        };
        let time = Timestamp::now().strftime("%Y-%m-%dT%H:%M:%SZ");
        let line = format!("{time} {}\n", escape_lines(words));
        let _ = file.write_all(line.as_bytes());
    }

    /// Calls `work`, and ends the process with a line in the file when that panics.
    /// The process must note its panics.
    pub fn watch<Done>(&self, work: impl FnOnce() -> Done) -> Done {
        catch(work).unwrap_or_else(|place| {
            let process = self.process;
            let words = format!("{process} ended, since tenter has a fault: {place}");
            self.write(words.as_bytes());
            process::exit(EXIT_FAILED.into())
        })
    }

    /// Watches `work` on a thread of its own.
    pub fn spawn(
        self: &Arc<Self>,
        work: impl FnOnce() + Send + 'static,
    ) -> io::Result<JoinHandle<()>> {
        let faults = Arc::clone(self);
        thread::Builder::new().spawn(move || faults.watch(work))
    }
}

/// Returns the words safe to print, with their line breaks kept and each line after the first indented.
fn escape_lines(words: &[u8]) -> String {
    let words = words.strip_suffix(b"\n").unwrap_or(words);
    let lines: Vec<String> = words
        .split(|&byte| byte == b'\n')
        .map(|line| {
            let tabs = line.iter().take_while(|&&byte| byte == b'\t').count();
            INDENT.repeat(tabs) + &escape::readable(&line[tabs..])
        })
        .collect();
    lines.join(&format!("\n{INDENT}"))
}

/// Returns the words that say what could not be done with the path, and why. A path need not be valid text.
pub(crate) fn failure(doing: &str, path: &Path, error: impl Display) -> Vec<u8> {
    let start = format!("{doing} ");
    let reason = format!(": {error}");
    [
        start.as_bytes(),
        path.as_os_str().as_bytes(),
        reason.as_bytes(),
    ]
    .concat()
}

thread_local! {
    /// Where in the code the last panic of this thread was.
    static PANICKED_AT: Cell<Option<String>> = const { Cell::new(None) };
}

/// Has every panic of this process kept for `catch`, and none printed, since its value can hold a secret.
pub(crate) fn note_panics() {
    panic::set_hook(Box::new(|about| {
        PANICKED_AT.set(about.location().map(ToString::to_string));
    }));
}

/// A panic that was caught on one thread, to go on with on another.
pub(crate) struct Panicked {
    value: Box<dyn Any + Send>,
    /// Where in the code it was.
    place: Option<String>,
}

/// Calls `work`, and returns a panic in it, so that another thread can go on with it.
/// The process must note its panics.
pub(crate) fn hold_panic<Done>(work: impl FnOnce() -> Done) -> Result<Done, Panicked> {
    panic::catch_unwind(AssertUnwindSafe(work)).map_err(|value| Panicked {
        value,
        place: PANICKED_AT.take(),
    })
}

/// Goes on with the panic on this thread.
pub(crate) fn resume_panic(panicked: Panicked) -> ! {
    PANICKED_AT.set(panicked.place);
    panic::resume_unwind(panicked.value)
}

/// Calls `work`, and returns for a panic in it where that was, with nothing of its value.
/// The process must note its panics.
pub(crate) fn catch<Done>(work: impl FnOnce() -> Done) -> Result<Done, String> {
    panic::catch_unwind(AssertUnwindSafe(work)).map_err(|_| {
        let place = PANICKED_AT.take();
        format!(
            "a panic at {}",
            place.as_deref().unwrap_or("an unknown place")
        )
    })
}
