//! The one wait of a door: it moves what the pipes of a program hold, and watches for what can end the wait,
//! so that one thread carries a command from its start to its end.

use std::io::{self, ErrorKind, Read};
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::os::unix::process::ExitStatusExt;
use std::process::{Child, ExitStatus};
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::io::{Errno, ioctl_fionbio};
use rustix::process::{Pid, PidfdFlags, Signal, pidfd_open, pidfd_send_signal};

use crate::camp::process::Started;

/// The most bytes that are kept of what a program of tenter's own writes to its errors.
pub(crate) const MOST_SAID: usize = 64 << 10;

/// How many bytes are read at a time.
const CHUNK: usize = 8 << 10;

/// What can end the wait for a command. Each part that is `None` never does.
#[derive(Clone, Copy, Default)]
pub struct Ends<'a> {
    /// The connection to the one who asked, which ends the wait when it is gone, and not when it is only half closed.
    pub asker: Option<BorrowedFd<'a>>,
    /// An open file that can be read, or hangs up, when the tent that asked has ended.
    pub tent: Option<BorrowedFd<'a>>,
    /// An open file that can be read, or hangs up, when the door that the request came through is to end.
    pub door: Option<BorrowedFd<'a>>,
    /// When the time for the command is over.
    pub deadline: Option<Instant>,
}

impl Ends<'_> {
    /// Reports whether the one who asked is gone, or the tent or the door has ended.
    /// The time for the command does not count.
    pub(crate) fn is_abandoned(&self) -> bool {
        let watched = Ends {
            deadline: None,
            ..*self
        };
        wait(None, &mut [], &[], &watched, Some(Instant::now())).is_ok_and(|wake| wake.has_ended)
    }
}

/// What a wait found.
pub(crate) struct Wake {
    /// Whether each of the other files is ready, in their order.
    pub ready: Vec<bool>,
    /// Whether one of the ends has come.
    pub has_ended: bool,
}

/// What is read from a pipe, of which the first bytes are kept and the rest is only taken.
pub(crate) struct Output {
    /// `None` when nothing more can come.
    pipe: Option<OwnedFd>,
    most: usize,
    pub kept: Vec<u8>,
    pub is_cut: bool,
}

impl Output {
    /// Returns what keeps at most `most` bytes of what comes through the pipe.
    pub fn new(pipe: impl Into<OwnedFd>, most: usize) -> io::Result<Self> {
        let pipe = pipe.into();
        ioctl_fionbio(&pipe, true)?;
        Ok(Self {
            pipe: Some(pipe),
            most,
            kept: Vec::new(),
            is_cut: false,
        })
    }

    /// Reports whether nothing more can come.
    pub fn is_done(&self) -> bool {
        self.pipe.is_none()
    }

    /// Takes all that can be read now.
    pub fn drain(&mut self) {
        while self.take() {}
    }

    /// Takes one piece of what can be read now, and reports whether there may be more.
    fn take(&mut self) -> bool {
        let Some(pipe) = &self.pipe else {
            return false;
        };
        let mut chunk = [0; CHUNK];
        match rustix::io::read(pipe, &mut chunk) {
            Ok(0) => self.pipe = None,
            Ok(count) => {
                let fits = count.min(self.most - self.kept.len());
                self.kept.extend_from_slice(&chunk[..fits]);
                self.is_cut |= fits < count;
                return true;
            }
            Err(Errno::AGAIN | Errno::INTR) => {}
            Err(_) => self.pipe = None,
        }
        false
    }
}

/// What is still to be written to a pipe or a socket, which is closed when all is written.
pub(crate) struct Input {
    /// `None` when all is written, or when nobody takes more.
    to: Option<OwnedFd>,
    content: Vec<u8>,
    written: usize,
    /// How much is written before the rest is held back, when some of it is.
    held_at: Option<usize>,
}

impl Input {
    /// Returns what writes `content` to `to`.
    pub fn new(to: impl Into<OwnedFd>, content: Vec<u8>) -> io::Result<Self> {
        let to = to.into();
        ioctl_fionbio(&to, true)?;
        Ok(Self {
            to: (!content.is_empty()).then_some(to),
            content,
            written: 0,
            held_at: None,
        })
    }

    /// Returns what writes `first`, which is not empty, to `to`, and then holds `rest` back until it is let go on.
    pub fn held_after(to: impl Into<OwnedFd>, mut first: Vec<u8>, rest: &[u8]) -> io::Result<Self> {
        let held_at = Some(first.len());
        first.extend_from_slice(rest);
        Ok(Self {
            held_at,
            ..Self::new(to, first)?
        })
    }

    /// Reports whether only what is held back is still to be written.
    pub fn is_held(&self) -> bool {
        self.to.is_some() && self.held_at == Some(self.written)
    }

    /// Lets what was held back be written.
    pub fn go_on(&mut self) {
        self.held_at = None;
        self.end_when_written();
    }

    /// Closes the pipe or the socket without writing more.
    pub fn end(&mut self) {
        self.to = None;
    }

    /// Closes the pipe or the socket when all is written.
    fn end_when_written(&mut self) {
        if self.held_at.is_none() && self.written == self.content.len() {
            self.to = None;
        }
    }

    /// Reports whether nothing more is to be written.
    pub fn is_done(&self) -> bool {
        self.to.is_none()
    }

    /// Writes what can be written now. A reader that has closed its end early is no fault.
    fn give(&mut self) {
        let Some(to) = &self.to else {
            return;
        };
        let end = self.held_at.unwrap_or(self.content.len());
        match rustix::io::write(to, &self.content[self.written..end]) {
            Ok(count) => self.written += count,
            Err(Errno::AGAIN | Errno::INTR) => {}
            Err(_) => self.end(),
        }
        self.end_when_written();
    }
}

/// Waits until a pipe can be passed on, one of `others` is ready, one of the ends comes, or `until` is reached,
/// and passes on what the pipes hold.
pub(crate) fn wait(
    mut input: Option<&mut Input>,
    outputs: &mut [&mut Output],
    others: &[(BorrowedFd, PollFlags)],
    ends: &Ends,
    until: Option<Instant>,
) -> io::Result<Wake> {
    let mut files: Vec<PollFd> = others
        .iter()
        .map(|&(file, flags)| PollFd::from_borrowed_fd(file, flags))
        .collect();
    // The kernel reports a hang-up whatever is asked for.
    let asked_at = files.len();
    if let Some(asker) = ends.asker {
        files.push(PollFd::from_borrowed_fd(asker, PollFlags::empty()));
    }
    for end in [ends.tent, ends.door].into_iter().flatten() {
        files.push(PollFd::from_borrowed_fd(end, PollFlags::IN));
    }
    let pipes_at = files.len();
    let writing = input.as_ref().filter(|input| !input.is_held());
    let to = writing.and_then(|input| input.to.as_ref());
    if let Some(to) = to {
        files.push(PollFd::new(to, PollFlags::OUT));
    }
    let has_input = to.is_some();
    for pipe in outputs.iter().filter_map(|output| output.pipe.as_ref()) {
        files.push(PollFd::new(pipe, PollFlags::IN));
    }
    let at = [until, ends.deadline].into_iter().flatten().min();
    let left = at.map(|at| at.saturating_duration_since(Instant::now()));
    let left = left.map(Timespec::try_from).transpose();
    match poll(&mut files, left.map_err(io::Error::other)?.as_ref()) {
        Ok(_) | Err(Errno::INTR) => {}
        Err(error) => return Err(error.into()),
    }
    let found: Vec<bool> = files
        .iter()
        .map(|file| !file.revents().is_empty())
        .collect();
    drop(files);

    let mut pipes = found[pipes_at..].iter();
    if has_input
        && pipes.next() == Some(&true)
        && let Some(input) = input.as_mut()
    {
        input.give();
    }
    let open = outputs.iter_mut().filter(|output| !output.is_done());
    for (output, &is_ready) in open.zip(pipes) {
        if is_ready {
            output.take();
        }
    }
    let is_over = ends.deadline.is_some_and(|at| Instant::now() >= at);
    Ok(Wake {
        ready: found[..asked_at].to_vec(),
        has_ended: is_over || found[asked_at..pipes_at].contains(&true),
    })
}

/// A child that is killed and waited for when this is dropped.
pub(crate) struct Running {
    child: Child,
    /// Can be read once the child has ended.
    held: OwnedFd,
    /// Is there only for a child that is to be followed.
    started: Option<Followed>,
}

/// What a child has started, which is noted each time before the child is asked to end or killed.
struct Followed {
    started: Started,
    /// Whether the child lived when that was last noted.
    is_known: bool,
}

impl Running {
    /// Takes the child, which must not have been waited for.
    pub fn new(mut child: Child) -> io::Result<Self> {
        match pidfd_open(Pid::from_child(&child), PidfdFlags::empty()) {
            Ok(held) => Ok(Self {
                child,
                held,
                started: None,
            }),
            Err(error) => {
                // Neither fails for a child that was not waited for.
                let _ = child.kill();
                let _ = child.wait();
                Err(error.into())
            }
        }
    }

    /// Returns the open child, which can be read once it has ended.
    pub fn held(&self) -> BorrowedFd<'_> {
        self.held.as_fd()
    }

    /// Has what the child starts followed, so that what is left of it can be found once the child is gone.
    pub fn follow_started(mut self) -> Self {
        self.started = Some(Followed {
            started: Started::by(Pid::from_child(&self.child)),
            is_known: false,
        });
        self
    }

    /// Returns what is left of all that the child had started when it was asked to end or killed by this.
    /// It returns nothing when that is not known, as when the child had ended before.
    /// The child must be gone, and its own processes get `longest` to end too.
    pub fn left_of_started(&self, longest: Duration) -> Option<Vec<Pid>> {
        let followed = self.started.as_ref().filter(|followed| followed.is_known)?;
        followed.started.left(Instant::now() + longest).ok()
    }

    /// Notes what the child has started by now, when that is followed and the child lives.
    fn note_started(&mut self) {
        let Some(followed) = &mut self.started else {
            return;
        };
        // What a child that has ended had started has another parent by now.
        let is_noted = followed.started.note().is_ok();
        let now = Timespec::default();
        let lives = poll(&mut [PollFd::new(&self.held, PollFlags::IN)], Some(&now)) == Ok(0);
        followed.is_known |= is_noted && lives;
    }

    /// Asks the child to end. It does not wait for that.
    pub fn ask_to_end(&mut self) {
        self.note_started();
        // This fails only when the child has ended.
        let _ = pidfd_send_signal(&self.held, Signal::TERM);
    }

    /// Kills the child at once, unless it has been waited for.
    pub fn kill(&mut self) {
        self.note_started();
        // This fails only for a child that is gone.
        let _ = self.child.kill();
    }

    /// Waits for the child to end, and returns how it did.
    pub fn wait(&mut self) -> io::Result<ExitStatus> {
        self.child.wait()
    }

    /// Waits for the child to end while it takes what it says, and kills it at `latest`.
    pub fn end_by(&mut self, said: &mut Output, latest: Instant) -> io::Result<ExitStatus> {
        let mut latest = Some(latest);
        loop {
            let others = [(self.held.as_fd(), PollFlags::IN)];
            let wake = wait(None, &mut [said], &others, &Ends::default(), latest)?;
            if wake.ready[0] {
                break;
            }
            if latest.is_some_and(|at| Instant::now() >= at) {
                self.kill();
                latest = None;
            }
        }
        said.drain();
        self.wait()
    }
}

impl Drop for Running {
    fn drop(&mut self) {
        // This fails only for a child that is gone.
        let _ = self.child.kill();
        // Nothing is left to tell how it ended.
        let _ = self.wait();
    }
}

/// Returns the words that tell how a program ended that did not end well, and nothing when it did.
pub(crate) fn how_it_ended(status: ExitStatus) -> Option<String> {
    let signal = status.signal().map(|signal| format!("signal {signal}"));
    signal.or_else(|| (!status.success()).then(|| status.to_string()))
}

/// Reads what can be read now from the socket into `line`, and reports whether the line is whole.
pub(crate) fn read_line(mut socket: impl Read, line: &mut Vec<u8>) -> io::Result<bool> {
    let mut chunk = [0; CHUNK];
    match socket.read(&mut chunk) {
        Ok(0) => Err(ErrorKind::UnexpectedEof.into()),
        Ok(count) => {
            line.extend_from_slice(&chunk[..count]);
            Ok(line.ends_with(b"\n"))
        }
        Err(error) if matches!(error.kind(), ErrorKind::WouldBlock | ErrorKind::Interrupted) => {
            Ok(false)
        }
        Err(error) => Err(error),
    }
}
