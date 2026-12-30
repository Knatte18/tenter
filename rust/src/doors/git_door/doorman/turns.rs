//! Has what must not run at once wait for its turn: the commands in one git folder, and those of the whole camp.

use std::collections::{HashMap, VecDeque};
use std::hash::Hash;
use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Mutex, MutexGuard, PoisonError};

use rustix::event::PollFlags;

use super::waiting::{Ends, wait};

/// Lets a number of holders at a time have a turn for each key, and the others wait in the order they came.
pub(super) struct Turns<Key> {
    most: usize,
    lines: Mutex<HashMap<Key, Line>>,
    next: AtomicU64,
}

/// Those who hold a turn of one key, and those who wait for one.
#[derive(Default)]
struct Line {
    taken: usize,
    /// Each with its number, and the end of a socket pair whose closing wakes it. Only a full line has any.
    waiting: VecDeque<(u64, UnixStream)>,
}

/// A turn, which the next one gets when this is dropped.
pub(super) struct Turn<'a, Key: Eq + Hash> {
    turns: &'a Turns<Key>,
    key: Key,
}

impl<Key: Clone + Eq + Hash> Turns<Key> {
    /// Returns turns of which `most`, which is above zero, can be held at once for each key.
    pub fn new(most: usize) -> Self {
        Self {
            most,
            lines: Mutex::new(HashMap::new()),
            next: AtomicU64::new(0),
        }
    }

    /// Waits for a turn of the key, unless one of the ends comes first.
    pub fn take(&self, key: Key, ends: &Ends) -> Result<Turn<'_, Key>, Vec<u8>> {
        let failed = |error: std::io::Error| {
            format!("the git doorman cannot wait for its turn: {error}").into_bytes()
        };
        let (number, woken) = {
            let mut lines = self.lines();
            let line = lines.entry(key.clone()).or_default();
            if line.taken < self.most {
                line.taken += 1;
                return Ok(Turn { turns: self, key });
            }
            let (woken, waker) = UnixStream::pair().map_err(failed)?;
            let number = self.next.fetch_add(1, Ordering::Relaxed);
            line.waiting.push_back((number, waker));
            (number, woken)
        };
        let others = [(woken.as_fd(), PollFlags::IN)];
        let stopped = loop {
            match wait(None, &mut [], &others, ends, None) {
                Ok(wake) if wake.has_ended => {
                    break b"the command was stopped while it waited".to_vec();
                }
                Ok(wake) if wake.ready[0] => return Ok(Turn { turns: self, key }),
                Ok(_) => {}
                Err(error) => break failed(error),
            }
        };
        let is_given = {
            let mut lines = self.lines();
            let line = lines
                .get_mut(&key)
                .expect("a line stays while one waits or holds a turn");
            let waited = line.waiting.len();
            line.waiting.retain(|(waiting, _)| *waiting != number);
            line.waiting.len() == waited
        };
        // A turn that was given meanwhile goes on to the next.
        if is_given {
            drop(Turn { turns: self, key });
        }
        Err(stopped)
    }
}

impl<Key: Eq + Hash> Turns<Key> {
    fn lines(&self) -> MutexGuard<'_, HashMap<Key, Line>> {
        self.lines.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Gives the turn of one holder to the first who waits.
    fn give_back(&self, key: &Key) {
        let mut lines = self.lines();
        let line = lines
            .get_mut(key)
            .expect("a line stays while a turn is held");
        if line.waiting.pop_front().is_none() {
            line.taken -= 1;
            if line.taken == 0 {
                lines.remove(key);
            }
        }
    }
}

impl<Key: Eq + Hash> Drop for Turn<'_, Key> {
    fn drop(&mut self) {
        self.turns.give_back(&self.key);
    }
}
