//! Has the login files that live tents use renewed, and tells requests what came of it.

use std::collections::{HashMap, HashSet};
use std::ffi::{OsStr, OsString};
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::path::PathBuf;
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::time::Instant;

use crate::faults::Faults;
use crate::finished::{List, Login};
use crate::list::Text;
use crate::login::timing::{Outcome, Step, Timing};
use crate::login::{have_renewed, look_at};

/// A login file, and what leads to the end of the key in it, with one name for each level.
#[derive(Clone, PartialEq, Eq, Hash)]
pub(super) struct LoginPlace {
    file: OsString,
    expires: Vec<OsString>,
}

/// Is called once with what a request is told.
pub(super) type Answer = Box<dyn FnOnce(Outcome) + Send>;

/// The login files that the live tents of a camp use.
pub(super) struct Renewals {
    /// The folder of the camp in the runtime folder.
    camp_folder: PathBuf,
    faults: Arc<Faults>,
    files: Mutex<Files>,
}

#[derive(Default)]
struct Files {
    used: HashMap<LoginPlace, Arc<Renewal>>,
    /// The files that no tent uses now, and that a try may have left unreadable.
    left_after_tries: HashSet<LoginPlace>,
}

/// A login file that at least one live tent uses, or that the last such tent has just let go of.
struct Renewal {
    place: LoginPlace,
    state: Mutex<State>,
    /// Is told when the file is to be looked at before the next look is due.
    woken: Condvar,
}

struct State {
    timing: Timing<Question>,
    /// The names of the tents that use the file.
    tents: HashSet<Vec<u8>>,
    is_woken: bool,
}

/// A request that waits for a login.
struct Question {
    tent: Vec<u8>,
    answer: Answer,
}

impl LoginPlace {
    /// Returns the place of the login when it is renewed.
    fn of(login: &Login) -> Option<Self> {
        login.renew.as_ref()?;
        let text = |text: &Text| OsStr::from_bytes(text.as_bytes()).to_owned();
        let expires = login.expires.as_deref().unwrap_or_default();
        Some(Self {
            file: login.file.as_path().into(),
            expires: expires.iter().map(text).collect(),
        })
    }

    /// Returns the login of each entry of the list, in their order, and nothing for an entry without one that is renewed.
    pub fn of_entries(list: &List) -> Vec<Option<Self>> {
        let logins = list.entries.iter().map(|entry| entry.login.as_ref());
        logins.map(|login| login.and_then(Self::of)).collect()
    }
}

impl Renewal {
    fn lock(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Changes the state, and has the file looked at.
    fn wake<Done>(&self, change: impl FnOnce(&mut State) -> Done) -> Done {
        let mut state = self.lock();
        state.is_woken = true;
        let done = change(&mut state);
        self.woken.notify_all();
        done
    }
}

impl Renewals {
    /// Returns the renewals of the camp with the folder, which has no tents yet.
    pub fn new(camp_folder: PathBuf, faults: Arc<Faults>) -> Self {
        Self {
            camp_folder,
            faults,
            files: Mutex::default(),
        }
    }

    fn lock_files(&self) -> MutexGuard<'_, Files> {
        self.files.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Keeps the logins of the tent with the name renewed until it is released, also after an error.
    pub fn use_for(self: &Arc<Self>, tent: &[u8], logins: &[Option<LoginPlace>]) -> io::Result<()> {
        let mut files = self.lock_files();
        for place in logins.iter().flatten() {
            if let Some(renewal) = files.used.get(place) {
                renewal.lock().tents.insert(tent.to_vec());
                continue;
            }
            let timing = if files.left_after_tries.contains(place) {
                Timing::after_tries()
            } else {
                Timing::new()
            };
            let renewal = Arc::new(Renewal {
                place: place.clone(),
                state: Mutex::new(State {
                    timing,
                    tents: HashSet::from([tent.to_vec()]),
                    is_woken: false,
                }),
                woken: Condvar::new(),
            });
            let (all, kept) = (Arc::clone(self), Arc::clone(&renewal));
            self.faults.spawn(move || all.keep_renewed(&kept))?;
            files.left_after_tries.remove(place);
            files.used.insert(place.clone(), renewal);
        }
        Ok(())
    }

    /// Lets go of the logins of the tent with the name, and tells its requests to ask again.
    pub fn release(&self, tent: &[u8]) {
        let mut questions = Vec::new();
        let mut files = self.lock_files();
        let Files {
            used,
            left_after_tries,
        } = &mut *files;
        used.retain(|place, renewal| {
            if !renewal.lock().tents.contains(tent) {
                return true;
            }
            renewal.wake(|state| {
                state.tents.remove(tent);
                questions.extend(state.timing.take_out(|question| question.tent == tent));
                let is_used = !state.tents.is_empty();
                if !is_used && state.timing.can_be_broken_by_a_try() {
                    left_after_tries.insert(place.clone());
                }
                is_used
            })
        });
        drop(files);
        for question in questions {
            (question.answer)(Outcome::StillRenewing);
        }
    }

    /// Has `answer` called when the login of the tent with the name is renewed, or is waited for no longer.
    /// It gives `answer` back when no live tent uses the login.
    pub fn ask(&self, tent: &[u8], place: &LoginPlace, answer: Answer) -> Result<(), Answer> {
        let files = self.lock_files();
        let Some(renewal) = files.used.get(place) else {
            return Err(answer);
        };
        let tent = tent.to_vec();
        renewal.wake(|state| {
            let question = Question { tent, answer };
            state.timing.ask(Instant::now(), question);
        });
        Ok(())
    }

    /// Has the file renewed each time that is due, until no tent uses it.
    fn keep_renewed(self: &Arc<Self>, renewal: &Arc<Renewal>) {
        loop {
            renewal.lock().is_woken = false;
            // The file can take a second to read, and nobody need wait for that.
            let key = look_at(&renewal.place.file, &renewal.place.expires);
            let mut state = renewal.lock();
            if state.tents.is_empty() {
                return;
            }
            let Step {
                begins_try,
                answers,
                next_look,
            } = state.timing.look(Instant::now(), key);
            drop(state);
            for (question, outcome) in answers {
                (question.answer)(outcome);
            }
            if begins_try {
                self.begin_try(renewal);
            }
            let left = next_look.saturating_duration_since(Instant::now());
            let state = renewal.lock();
            let is_early = |state: &mut State| !state.is_woken;
            // A failure here means only that another thread panicked, which ends the process.
            drop(renewal.woken.wait_timeout_while(state, left, is_early));
        }
    }

    /// Renews the file on a thread of its own, since that can take minutes.
    fn begin_try(self: &Arc<Self>, renewal: &Arc<Renewal>) {
        let (all, tried) = (Arc::clone(self), Arc::clone(renewal));
        let started = self.faults.spawn(move || {
            let LoginPlace { file, expires } = &tried.place;
            let renewed = have_renewed(&all.camp_folder, file, expires);
            all.end_try(&tried, renewed.err().unwrap_or_default());
        });
        if let Err(error) = started {
            let words = format!("no thread can be started to renew a login: {error}");
            self.end_try(renewal, words.into_bytes());
        }
    }

    /// Ends the try, and reports what went wrong when that is news. The fault is empty when nothing did.
    fn end_try(&self, renewal: &Renewal, fault: Vec<u8>) {
        // The last tent can have ended while the try was under way, and another can use the file by now.
        let mut files = self.lock_files();
        if fault.is_empty() {
            files.left_after_tries.remove(&renewal.place);
        } else if let Some(now_used) = files.used.get(&renewal.place)
            && !std::ptr::eq(now_used.as_ref(), renewal)
        {
            now_used.wake(|state| state.timing.count_earlier_try());
        }
        drop(files);
        if renewal.wake(|state| state.timing.end_try(fault.clone())) {
            self.faults.write(&fault);
        }
    }
}
