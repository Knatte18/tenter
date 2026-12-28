//! Carries input, output and errors between a tent and whoever made it, so that no program there holds a file from outside.

use std::fs::File;
use std::io::{self, ErrorKind, PipeReader, PipeWriter, Read, Write};
use std::os::fd::{AsFd, OwnedFd};
use std::sync::mpsc::{self, Sender};
use std::thread::{self, JoinHandle};
use std::time::Duration;

/// How many bytes are read at once.
const CHUNK: usize = 32 << 10;

/// The wait before the next try at a stream that is full or empty, and that does not block.
const PAUSE: Duration = Duration::from_millis(10);

/// The ends of a tent's input, output and errors that stay outside.
pub struct Outside {
    input: PipeWriter,
    output: PipeReader,
    errors: PipeReader,
}

/// The ends of input, output and errors that the tent gets.
pub struct Inside {
    pub input: OwnedFd,
    pub output: OwnedFd,
    pub errors: OwnedFd,
}

/// Threads that wait for the ends of a tent's pipes, to copy between them and this process's streams.
/// They end without copying anything when this is dropped.
pub struct Carriers {
    input: Sender<PipeWriter>,
    output: Sender<PipeReader>,
    errors: Sender<PipeReader>,
    /// Those of output and errors.
    copying: [JoinHandle<io::Result<()>>; 2],
}

/// Output and errors that are being copied.
pub struct Carried([JoinHandle<io::Result<()>>; 2]);

/// Opens three pipes, and returns both sides of them.
pub fn pipes() -> io::Result<(Outside, Inside)> {
    let (their_input, input) = io::pipe()?;
    let (output, their_output) = io::pipe()?;
    let (errors, their_errors) = io::pipe()?;
    let outside = Outside {
        input,
        output,
        errors,
    };
    let inside = Inside {
        input: their_input.into(),
        output: their_output.into(),
        errors: their_errors.into(),
    };
    Ok((outside, inside))
}

impl Outside {
    /// Returns all that the tent has written to errors, once nobody in it can write there.
    pub fn read_errors(mut self) -> io::Result<Vec<u8>> {
        let mut written = Vec::new();
        self.errors.read_to_end(&mut written)?;
        Ok(written)
    }
}

impl Carriers {
    /// Takes hold of this process's input, output and errors, and starts the threads that will copy.
    pub fn ready() -> io::Result<Self> {
        let input = File::from(io::stdin().as_fd().try_clone_to_owned()?);
        let output = File::from(io::stdout().as_fd().try_clone_to_owned()?);
        let errors = File::from(io::stderr().as_fd().try_clone_to_owned()?);
        // Input may still be waited for when the tent has ended, so nobody waits for this one.
        let (input, _) = start(move |to: PipeWriter| copy(input, to))?;
        let (output, copying_output) = start(move |from: PipeReader| copy(from, output))?;
        let (errors, copying_errors) = start(move |from: PipeReader| copy(from, errors))?;
        Ok(Self {
            input,
            output,
            errors,
            copying: [copying_output, copying_errors],
        })
    }

    /// Begins to copy this process's input to the tent, and the tent's output and errors to those of this process.
    pub fn carry(self, tent: Outside) -> Carried {
        let waits = "the thread waits for its end";
        self.input.send(tent.input).expect(waits);
        self.output.send(tent.output).expect(waits);
        self.errors.send(tent.errors).expect(waits);
        Carried(self.copying)
    }
}

impl Carried {
    /// Waits until all is copied, and gives an error when a part is lost. A reader that is gone is no error.
    pub fn wait(self) -> io::Result<()> {
        let ended = self
            .0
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

/// Starts a thread that waits for the end of a pipe and then does the copying with it, and returns where to send
/// that end. It copies nothing when no end can come any more.
fn start<E: Send + 'static>(
    copying: impl FnOnce(E) -> io::Result<()> + Send + 'static,
) -> io::Result<(Sender<E>, JoinHandle<io::Result<()>>)> {
    let (sender, receiver) = mpsc::channel();
    let thread = thread::Builder::new().spawn(move || receiver.recv().map_or(Ok(()), copying))?;
    Ok((sender, thread))
}

/// Copies from one to the other until either ends. Both are closed then.
fn copy(mut from: impl Read, mut to: impl Write) -> io::Result<()> {
    let mut chunk = vec![0; CHUNK];
    loop {
        let count = retry(|| from.read(&mut chunk))?;
        if count == 0 {
            return Ok(());
        }
        let mut left = &chunk[..count];
        while !left.is_empty() {
            let written = retry(|| to.write(left))?;
            if written == 0 {
                return Err(ErrorKind::WriteZero.into());
            }
            left = &left[written..];
        }
    }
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
