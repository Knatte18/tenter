//! Decides when a login file is renewed, and how long a request waits for that.
//! It reads no file and no clock, and starts nothing.

use std::time::{Duration, Instant};

use serde::Serialize;

use super::RENEW_BEFORE;

/// The time between two looks at a file that no request waits for.
const LOOK_PAUSE: Duration = Duration::from_secs(10);

/// The time between two looks while a request waits.
const WAIT_PAUSE: Duration = Duration::from_secs(1);

/// The time between the starts of two tries.
const TRY_PAUSE: Duration = Duration::from_secs(30);

/// How long tries that do not help follow each other so closely.
const LONGEST_TRYING: Duration = Duration::from_mins(5);

/// The time between the starts of two tries after that.
const REST_PAUSE: Duration = Duration::from_mins(5);

/// How long a request waits for a renewal.
const LONGEST_WAIT: Duration = Duration::from_secs(30);

/// What a look at a login file found.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Key {
    /// There is no file, so it has nothing to renew.
    Missing,
    /// The file is there and cannot be read. Only a try to renew it is followed by another.
    Unreadable,
    Good,
    /// The key ends so soon that it is renewed.
    EndsSoon,
    /// The key has ended, or the file does not tell when it does.
    Ended,
}

impl Key {
    /// Returns the state of a key at the time `now`, when the file says that it ends at `end`.
    /// Both are in nanoseconds since the start of 1970.
    pub fn at(now: i128, end: Option<i128>) -> Self {
        match end.map(|end| end - now) {
            Some(left) if left > RENEW_BEFORE.as_nanos() as i128 => Self::Good,
            Some(left) if left > 0 => Self::EndsSoon,
            _ => Self::Ended,
        }
    }
}

/// What a request that waits for a login is told.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "kebab-case")]
pub enum Outcome {
    /// The login file is worth reading again.
    Renewed,
    /// It can help to ask again.
    StillRenewing,
    /// Tries to renew the login have not helped.
    NotRenewed,
}

/// What is to be done after a look at the file.
pub struct Step<Question> {
    /// Whether a try to renew the file begins now. Its end must then be told.
    pub begins_try: bool,
    /// The requests that wait no longer, and what each is told.
    pub answers: Vec<(Question, Outcome)>,
    /// When to look at the file again, unless a request or the end of a try comes first.
    pub next_look: Instant,
}

/// What is known about the renewing of one login file.
/// Its times are by a clock that stands still while the machine sleeps.
pub struct Timing<Question> {
    is_under_way: bool,
    /// When the last try began.
    last_try: Option<Instant>,
    /// When the first of the tries that have not helped began.
    first_try: Option<Instant>,
    /// Whether a try may have left the file as it is: one began, here or before,
    /// and since then none has helped and the file was not found missing.
    has_tried: bool,
    /// Whether the last look found a key in the file while no try was under way.
    is_seen_readable: bool,
    /// What went wrong last, and empty since the file was renewed.
    last_fault: Vec<u8>,
    /// The requests that wait, each with the time when it waits no longer.
    waiting: Vec<(Instant, Question)>,
}

impl<Question> Timing<Question> {
    /// Returns the timing of a file that was never renewed, and that no request waits for.
    pub fn new() -> Self {
        Self {
            is_under_way: false,
            last_try: None,
            first_try: None,
            has_tried: false,
            is_seen_readable: false,
            last_fault: Vec::new(),
            waiting: Vec::new(),
        }
    }

    /// Returns the timing of a file that earlier tries may have left unreadable, and that no request waits for.
    pub fn after_tries() -> Self {
        let mut timing = Self::new();
        timing.count_earlier_try();
        timing
    }

    /// Counts a try from elsewhere that may have left the file unreadable.
    pub fn count_earlier_try(&mut self) {
        self.has_tried = true;
        self.is_seen_readable = false;
    }

    /// Reports whether a try may still have left the file unreadable, or yet do so.
    pub fn can_be_broken_by_a_try(&self) -> bool {
        self.has_tried && !self.is_seen_readable
    }

    /// Lets a request wait from the time `now` on. The file is to be looked at right after.
    pub fn ask(&mut self, now: Instant, question: Question) {
        self.waiting.push((now + LONGEST_WAIT, question));
    }

    /// Takes the requests out that `is_unwanted` holds for.
    pub fn take_out(&mut self, is_unwanted: impl Fn(&Question) -> bool) -> Vec<Question> {
        let unwanted = self.waiting.extract_if(.., |(_, one)| is_unwanted(one));
        unwanted.map(|(_, question)| question).collect()
    }

    /// Returns what to do at the time `now`, after a look at the file.
    pub fn look(&mut self, now: Instant, key: Key) -> Step<Question> {
        let mut begins_try = false;
        // Without a try before it, someone else is writing the file or has broken it.
        let is_left_alone = key == Key::Unreadable && !self.has_tried;
        self.is_seen_readable =
            !self.is_under_way && !matches!(key, Key::Missing | Key::Unreadable);
        match key {
            Key::Unreadable if is_left_alone => {}
            // A command can remove the file before it writes the new one.
            Key::Missing | Key::Good if self.is_under_way => {}
            Key::Missing => self.forget_tries(),
            Key::Good => {
                self.forget_tries();
                self.last_fault.clear();
            }
            Key::Unreadable | Key::EndsSoon | Key::Ended => {
                begins_try = self.begin_try_when_due(now);
            }
        }
        let has_given_up = self.has_given_up(now);
        let outcome = match key {
            Key::Missing | Key::Good | Key::EndsSoon => Outcome::Renewed,
            Key::Unreadable | Key::Ended if has_given_up => Outcome::NotRenewed,
            Key::Unreadable | Key::Ended => Outcome::StillRenewing,
        };
        let answered = self.waiting.extract_if(.., |(until, _)| {
            outcome != Outcome::StillRenewing || is_left_alone || *until <= now
        });
        let answers = answered.map(|(_, question)| (question, outcome)).collect();
        let first_end = self.waiting.iter().map(|(until, _)| *until).min();
        Step {
            begins_try,
            answers,
            next_look: first_end.map_or(now + LOOK_PAUSE, |until| until.min(now + WAIT_PAUSE)),
        }
    }

    /// Begins a try, unless one is under way or the last one is too recent, and reports whether it did.
    fn begin_try_when_due(&mut self, now: Instant) -> bool {
        let pause = if self.has_given_up(now) {
            REST_PAUSE
        } else {
            TRY_PAUSE
        };
        let is_recent = self.last_try.is_some_and(|last| now - last < pause);
        if self.is_under_way || is_recent {
            return false;
        }
        self.is_under_way = true;
        self.last_try = Some(now);
        self.first_try.get_or_insert(now);
        self.has_tried = true;
        self.is_seen_readable = false;
        true
    }

    /// Lets the tries so far count no longer.
    fn forget_tries(&mut self) {
        self.first_try = None;
        self.has_tried = false;
    }

    /// Ends the try that is under way, and reports whether what went wrong is news. The fault is empty when nothing did.
    /// The file is to be looked at right after.
    pub fn end_try(&mut self, fault: Vec<u8>) -> bool {
        self.is_under_way = false;
        if fault.is_empty() {
            self.forget_tries();
        }
        let is_news = !fault.is_empty() && fault != self.last_fault;
        self.last_fault = fault;
        is_news
    }

    /// Reports whether tries have not helped for so long that requests no longer wait for the next.
    fn has_given_up(&self, now: Instant) -> bool {
        self.first_try
            .is_some_and(|first| now - first >= LONGEST_TRYING)
    }
}

impl<Question> Default for Timing<Question> {
    fn default() -> Self {
        Self::new()
    }
}
