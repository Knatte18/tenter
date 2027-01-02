//! The room for questions, where git tells the doorman what it must know before and after a command.
//! The questions of one command share that room, and nothing can be written in it.

use std::io;
use std::marker::PhantomData;
use std::os::fd::{AsFd, AsRawFd, OwnedFd};
use std::os::unix::net::UnixStream;
use std::process::Stdio;
use std::time::{Duration, Instant};

use rustix::event::PollFlags;

use super::maker::{
    ADVICE_WHEN_ENDED, Folder, Maker, could_not_run, how_it_went, words_for_left_bwrap,
};
use super::notes::{Broken, LONGEST_ENDING};
use super::rooms::{Done, GRACE_AFTER_ASKING, Report};
use crate::camp::process::kill_started;
use crate::camp::read_first_process;
use crate::doors::door::waiting::{Ends, Input, MOST_SAID, Output, Running, read_line, wait};
use crate::list::ForRoom;
use crate::refusal::Refusal;
use crate::rooms::{Answer, Order};

/// The room where git answers the doorman's questions about one command.
/// It is ended and removed when this is dropped.
pub(super) struct Questions {
    /// `None` once the room is being ended.
    folder: Option<Folder>,
    /// Leads to the room, where each question is an order. `None` once the room is of no more use.
    socket: Option<UnixStream>,
    program: Option<Running>,
    said: Output,
    report: Report,
    /// Whether the user was told that a `bwrap` may be left of the room.
    is_reported: bool,
    /// The kernel kills the room with the thread that started it, so this stays on that thread.
    thread: PhantomData<*const ()>,
}

/// What can go wrong with one order.
enum Failed {
    /// The program never ran, and the room can take the next order.
    NotStarted(i32),
    /// The room is of no more use.
    Lost(&'static str, io::Error),
}

impl Questions {
    /// Begins to make the room that the list tells of, which must take no orders yet.
    /// It does not wait until the room is made: the first question does.
    pub fn open(maker: &Maker, mut list: ForRoom, report: Report) -> Result<Self, Vec<u8>> {
        let failed = |error: io::Error| could_not_run(error.to_string().as_bytes());
        let folder = maker.new_folder()?;
        let (ours, theirs) = UnixStream::pair().map_err(failed)?;
        ours.set_nonblocking(true).map_err(failed)?;
        let (said, says) = io::pipe().map_err(failed)?;
        let said = Output::new(said, MOST_SAID).map_err(failed)?;
        let theirs = OwnedFd::from(theirs);
        // The program gets the socket under the number that it has here.
        list.orders = u32::try_from(theirs.as_raw_fd()).ok();
        let also = says.try_clone().map_err(failed)?;
        let stdio = [Stdio::null(), says.into(), also.into()];
        let program = maker.start(&folder, list, vec![theirs], stdio)?;
        Ok(Self {
            folder: Some(folder),
            socket: Some(ours),
            program: Some(program),
            said,
            report,
            is_reported: false,
            thread: PhantomData,
        })
    }

    /// Runs the git of the order in the room, with `input`, and keeps at most `most` bytes of each output.
    /// The room is ended when one of the ends comes meanwhile.
    /// What is left of it after five seconds is given up and reported.
    pub fn run(
        &mut self,
        order: &Order,
        input: &[u8],
        most: usize,
        ends: &Ends,
    ) -> Result<Done, Broken> {
        let failed = match self.order(order, input, most, ends) {
            Ok(done) => return Ok(done),
            Err(failed) => failed,
        };
        let no_answer =
            |words: &str| format!("the git doorman got no answer from git: {words}").into_bytes();
        match failed {
            Failed::NotStarted(number) => {
                let refusal = Refusal::NotStarted {
                    name: b"git".to_vec(),
                    number,
                };
                Err(Broken::BeforeGit(no_answer(&refusal.to_string())))
            }
            Failed::Lost(when, error) => {
                // A room that was not made tells why when its program has ended, and any other ends with its socket.
                self.socket = None;
                if let (Some(program), Some(folder)) = (&mut self.program, &self.folder) {
                    let ended = program.end_by(&mut self.said, Instant::now() + LONGEST_ENDING);
                    how_it_went(folder, &self.said.kept, ended.ok())?;
                }
                let words = format!("{when}: {error}: {ADVICE_WHEN_ENDED}");
                Err(Broken::AfterStart(no_answer(&words)))
            }
        }
    }

    /// Gives the room an order for git, and waits for the answer and all that git writes.
    fn order(
        &mut self,
        order: &Order,
        input: &[u8],
        most: usize,
        ends: &Ends,
    ) -> Result<Done, Failed> {
        const BEFORE: &str = "the room ended before git was started";
        // The room can take an order and end before it starts git.
        const WHILE: &str = "the room ended before git had answered";
        let before = |error: io::Error| Failed::Lost(BEFORE, error);
        let during = |error: io::Error| Failed::Lost(WHILE, error);
        let socket = self
            .socket
            .as_ref()
            .ok_or_else(|| before(io::ErrorKind::NotConnected.into()))?;
        let (their_input, to_git) = io::pipe().map_err(before)?;
        let (from_git, their_output) = io::pipe().map_err(before)?;
        let (errors_from_git, their_errors) = io::pipe().map_err(before)?;
        let mut to_git = Input::new(to_git, input.to_vec()).map_err(before)?;
        let mut output = Output::new(from_git, most).map_err(before)?;
        let mut errors = Output::new(errors_from_git, most).map_err(before)?;
        let files = [
            their_input.as_fd(),
            their_output.as_fd(),
            their_errors.as_fd(),
        ];
        let rest = order.send(socket, files).map_err(before)?;
        drop((their_input, their_output, their_errors));
        let to_room = socket.try_clone().map_err(before)?;
        let mut rest = Input::new(OwnedFd::from(to_room), rest).map_err(before)?;

        let mut ends = *ends;
        // When a room that was asked to end is killed, and when what still holds the pipes is given up.
        let mut kill_at: Option<Instant> = None;
        let mut give_up_at: Option<Instant> = None;
        let mut line = Vec::new();
        let mut answer = None;
        while answer.is_none() || !output.is_done() || !errors.is_done() {
            let others: &[_] = match answer {
                None => &[(socket.as_fd(), PollFlags::IN)],
                Some(_) => &[],
            };
            // The rest of a long order goes out before git can read its input.
            let writes = if rest.is_done() {
                &mut to_git
            } else {
                &mut rest
            };
            let outputs = &mut [&mut output, &mut errors, &mut self.said];
            let until = [kill_at, give_up_at].into_iter().flatten().min();
            let wake = wait(Some(writes), outputs, others, &ends, until).map_err(during)?;
            let now = Instant::now();
            if wake.has_ended {
                ends = Ends::default();
                give_up_at = Some(now + LONGEST_ENDING);
                kill_at = Some(now);
                if let (Some(program), Some(folder)) = (&mut self.program, &self.folder)
                    && !folder.may_have_room()
                {
                    // Only the program that makes the room can find all that it has started of it.
                    program.ask_to_end();
                    kill_at = Some(now + GRACE_AFTER_ASKING);
                }
            }
            if kill_at.is_some_and(|at| now >= at) {
                if let Some(program) = &mut self.program {
                    program.kill();
                }
                kill_at = None;
            }
            if give_up_at.is_some_and(|at| now >= at) {
                let what = format!(
                    "the git doorman ended a git room, and a process of it has not ended after {LONGEST_ENDING:?}"
                );
                // Something holds the room, also when it is none of the processes that are known.
                let program = self.program.as_ref();
                let left = program.and_then(|program| program.left_of_started(Duration::ZERO));
                (self.report)(&words_for_left_bwrap(&what, &left.unwrap_or_default()));
                self.is_reported = true;
                return Err(during(io::ErrorKind::TimedOut.into()));
            }
            if wake.ready.first() == Some(&true) && read_line(socket, &mut line).map_err(during)? {
                answer = Some(Answer::read(&line).map_err(during)?);
            }
        }
        match answer.expect("the loop ends only with an answer").result() {
            Ok(code) => Ok(Done {
                is_cut: output.is_cut || errors.is_cut,
                output: output.kept,
                errors: errors.kept,
                code,
            }),
            Err(number) => Err(Failed::NotStarted(number)),
        }
    }

    /// Ends the room and removes its folder, which stays while its first process cannot be ended.
    fn end(&mut self) -> Result<(), Vec<u8>> {
        let Some(folder) = self.folder.take() else {
            return Ok(());
        };
        if let Some(mut program) = self.program.take()
            && !folder.may_have_room()
        {
            // Only the program that makes the room can find all that it has started of it.
            program.ask_to_end();
            // The program is killed below when this fails.
            let ended = program.end_by(&mut self.said, Instant::now() + GRACE_AFTER_ASKING);
            let words = ended
                .ok()
                .and_then(|status| folder.words_if_maker_was_killed(&program, status));
            if let Some(words) = words.filter(|_| !self.is_reported) {
                (self.report)(&words);
            }
        }
        // The program is killed and waited for by now, and holds the lock of the folder no longer.
        self.socket = None;
        let ended = read_first_process(folder.path()).and_then(|first| {
            first.map_or(Ok(()), |first| {
                kill_started(
                    first.first_process,
                    first.first_process_start,
                    LONGEST_ENDING,
                )
            })
        });
        match ended {
            Ok(()) => folder.remove(),
            Err(error) => {
                folder.keep();
                Err(error.to_string().into_bytes())
            }
        }
    }
}

impl Drop for Questions {
    fn drop(&mut self) {
        if let Err(error) = self.end() {
            let start: &[u8] = b"the git doorman could not clear up after a command: ";
            (self.report)(&[start, &error].concat());
        }
    }
}
