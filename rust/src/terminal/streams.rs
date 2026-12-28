//! Opens what a tent's program reads and writes through, and carries it to and from this process's own streams.

use std::fs::File;
use std::io::{self, ErrorKind, PipeReader, PipeWriter, Read, Write};
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::sync::mpsc::{self, Sender};
use std::sync::{Arc, Weak};
use std::thread::{self, JoinHandle};
use std::time::Duration;

use super::Terminal;
use super::keys::{self, Gate};
use super::outer::{Outer, open_inner};
use super::screen::{self, Keys, Screen};

/// How many bytes are read at once.
pub const CHUNK: usize = 32 << 10;

/// The wait before the next try at a stream that is full or empty, and that does not block.
const PAUSE: Duration = Duration::from_millis(10);

/// The ends of a tent's input, output and errors that stay outside.
pub struct Outside {
    outer: Outer,
    ends: Ends,
}

/// What the program has at the other side.
enum Ends {
    Pipes {
        input: PipeWriter,
        output: PipeReader,
        errors: PipeReader,
    },
    Terminal {
        terminal: File,
        /// Without it, errors go to the terminal too.
        errors: Option<PipeReader>,
    },
}

/// The ends of input, output and errors that the tent gets.
pub struct Inside {
    pub input: OwnedFd,
    pub output: OwnedFd,
    pub errors: OwnedFd,
}

/// Opens a terminal for the program when this process has one for both input and output, and three pipes otherwise.
/// Errors go through a pipe of their own unless they are a terminal too. Returns both sides.
pub fn open() -> io::Result<(Outside, Inside)> {
    let outer = Outer::look();
    if !outer.has_output() {
        let (ends, inside) = open_pipes()?;
        return Ok((Outside { outer, ends }, inside));
    }
    let (terminal, theirs) = open_inner()?;
    let (errors, their_errors) = if outer == Outer::All {
        (None, theirs.try_clone()?)
    } else {
        let (errors, their_errors) = io::pipe()?;
        (Some(errors), their_errors.into())
    };
    let inside = Inside {
        input: theirs.try_clone()?,
        output: theirs,
        errors: their_errors,
    };
    let ends = Ends::Terminal { terminal, errors };
    Ok((Outside { outer, ends }, inside))
}

/// Opens three pipes, and returns both sides of them.
fn open_pipes() -> io::Result<(Ends, Inside)> {
    let (their_input, input) = io::pipe()?;
    let (output, their_output) = io::pipe()?;
    let (errors, their_errors) = io::pipe()?;
    let ends = Ends::Pipes {
        input,
        output,
        errors,
    };
    let inside = Inside {
        input: their_input.into(),
        output: their_output.into(),
        errors: their_errors.into(),
    };
    Ok((ends, inside))
}

impl Outside {
    /// Returns all that the tent has written to errors, once nobody in it can write there.
    /// With one terminal for both, that is what it has written to output too.
    pub fn read_errors(self) -> io::Result<Vec<u8>> {
        match self.ends {
            Ends::Pipes { mut errors, .. }
            | Ends::Terminal {
                errors: Some(mut errors),
                ..
            } => {
                let mut written = Vec::new();
                errors.read_to_end(&mut written)?;
                Ok(written)
            }
            Ends::Terminal {
                terminal,
                errors: None,
            } => screen::read_all(terminal),
        }
    }
}

/// What one thread copies.
type Job = Box<dyn FnOnce() -> io::Result<()> + Send>;

/// Threads that wait for the ends of a tent's streams, to copy between them and this process's own.
/// They end without copying anything when this is dropped.
pub struct Carriers {
    input: (File, Sender<Job>),
    output: (File, Sender<Job>),
    errors: (File, Sender<Job>),
    /// Closing the second end tells whoever reads the first that the terminal outside is gone.
    hang_up: (PipeReader, PipeWriter),
    copying: Copying,
}

impl Carriers {
    /// Takes hold of this process's input, output and errors, and starts the threads that will copy.
    pub fn ready() -> io::Result<Self> {
        let input = File::from(io::stdin().as_fd().try_clone_to_owned()?);
        let output = File::from(io::stdout().as_fd().try_clone_to_owned()?);
        let errors = File::from(io::stderr().as_fd().try_clone_to_owned()?);
        let (ended, output_ends) = io::pipe()?;
        let errors_end = output_ends.try_clone()?;
        // Input may still be waited for when the tent has ended, so nobody waits for this one.
        let (copy_input, _) = start(None)?;
        let (copy_output, copying_output) = start(Some(output_ends))?;
        let (copy_errors, copying_errors) = start(Some(errors_end))?;
        Ok(Self {
            input: (input, copy_input),
            output: (output, copy_output),
            errors: (errors, copy_errors),
            hang_up: io::pipe()?,
            copying: Copying {
                ended,
                threads: [copying_output, copying_errors],
            },
        })
    }

    /// Begins to copy this process's input to the tent, and the tent's output and errors to those of this process.
    /// Input that is a terminal is copied only while that terminal is taken, which it is not yet.
    pub fn carry(self, tent: Outside) -> (Terminal, Copying) {
        let (input, copy_input) = self.input;
        let (output, copy_output) = self.output;
        let (errors, copy_errors) = self.errors;
        let (hung_up, hang_up) = self.hang_up;

        let mut shown = Weak::new();
        let to_program: Box<dyn Write + Send>;
        let from_errors;
        match tent.ends {
            Ends::Pipes {
                input: to,
                output: from,
                errors,
            } => {
                to_program = Box::new(to);
                from_errors = Some(errors);
                give(&copy_output, move || copy(from, output));
            }
            Ends::Terminal { terminal, errors } => {
                let screen = Arc::new(Screen::new(terminal, output));
                shown = Arc::downgrade(&screen);
                to_program = Box::new(Keys {
                    screen: shown.clone(),
                    hang_up,
                });
                from_errors = errors;
                give(&copy_output, move || screen.carry(&hung_up));
            }
        }
        if let Some(from) = from_errors {
            give(&copy_errors, move || copy(from, errors));
        }
        let gate = Arc::new(Gate::default());
        if tent.outer.has_input() {
            let gate = Arc::clone(&gate);
            give(&copy_input, move || keys::carry(&gate, to_program));
        } else {
            give(&copy_input, move || copy(input, to_program));
        }
        let terminal = Terminal {
            outer: tent.outer,
            gate,
            screen: shown,
            before: None,
        };
        (terminal, self.copying)
    }
}

/// Output and errors that are being copied. Its open file can be read when all is copied.
pub struct Copying {
    ended: PipeReader,
    threads: [JoinHandle<io::Result<()>>; 2],
}

impl AsFd for Copying {
    fn as_fd(&self) -> BorrowedFd<'_> {
        self.ended.as_fd()
    }
}

impl Copying {
    /// Waits until all is copied, and gives an error when a part is lost. A reader that is gone is no error.
    pub fn wait(self) -> io::Result<()> {
        let ended = self
            .threads
            .map(|copying| copying.join().expect("copying never panics"));
        for result in ended {
            match result {
                Err(error) if error.kind() != ErrorKind::BrokenPipe => return Err(error),
                _ => {}
            }
        }
        Ok(())
    }
}

/// Starts a thread that waits for a job and does it, and returns where to send the job.
/// The thread does nothing when no job can come any more. It closes `ended` when it is done.
fn start(ended: Option<PipeWriter>) -> io::Result<(Sender<Job>, JoinHandle<io::Result<()>>)> {
    let (sender, receiver) = mpsc::channel::<Job>();
    let thread = thread::Builder::new().spawn(move || {
        let copied = receiver.recv().map_or(Ok(()), |job| job());
        drop(ended);
        copied
    })?;
    Ok((sender, thread))
}

/// Gives the job to the thread that waits for it.
fn give(thread: &Sender<Job>, job: impl FnOnce() -> io::Result<()> + Send + 'static) {
    let given = thread.send(Box::new(job));
    given.expect("the thread waits for its job");
}

/// Copies from one to the other until either ends. Both are closed then.
pub fn copy(mut from: impl Read, mut to: impl Write) -> io::Result<()> {
    let mut chunk = vec![0; CHUNK];
    loop {
        let count = retry(|| from.read(&mut chunk))?;
        if count == 0 {
            return Ok(());
        }
        write_all(&mut to, &chunk[..count])?;
    }
}

/// Writes all the bytes, and waits while the stream is full.
pub fn write_all(to: &mut impl Write, mut bytes: &[u8]) -> io::Result<()> {
    while !bytes.is_empty() {
        let written = retry(|| to.write(bytes))?;
        if written == 0 {
            return Err(ErrorKind::WriteZero.into());
        }
        bytes = &bytes[written..];
    }
    Ok(())
}

/// Makes the attempt until it neither is interrupted nor would have to wait.
fn retry(mut attempt: impl FnMut() -> io::Result<usize>) -> io::Result<usize> {
    loop {
        match attempt() {
            Err(error) if error.kind() == ErrorKind::Interrupted => {}
            // Another program can make a stream outside non-blocking.
            Err(error) if error.kind() == ErrorKind::WouldBlock => thread::sleep(PAUSE),
            done => return done,
        }
    }
}
