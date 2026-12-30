//! Serves the live tents of the camp, by the git doorman, the proxy and the desk for proposals, until each tent ends.

use std::collections::HashMap;
use std::ffi::OsStr;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::path::PathBuf;
use std::sync::{Arc, Mutex, MutexGuard, OnceLock, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use super::renewals::{LoginPlace, Renewals};
use crate::ask::serve::Desk;
use crate::camp::process::HeldProcess;
use crate::camp::{Camps, HeldTent};
use crate::doors::git_door::doorman::serve::GitDoorman;
use crate::faults::Faults;
use crate::finished::Network;
use crate::helper::{Asked, Helper, Undone};
use crate::login::timing::Outcome;

/// Why a tent is not served.
#[derive(Clone)]
pub(crate) enum NotServed {
    /// The process that was asked is ending, so it cannot tell: another one may take its place.
    Ending,
    /// The tent ended first.
    Ended,
    /// Any other reason. The words can hold bytes of a path as they are.
    Because(Vec<u8>),
}

impl From<Undone> for NotServed {
    fn from(undone: Undone) -> Self {
        match undone {
            Undone::CalledOff => Self::Ending,
            Undone::Because(reason) => Self::Because(reason),
        }
    }
}

/// The tents that the daemon serves, and what serves them.
pub(super) struct Serving {
    pub camps: Camps,
    pub camp_folder: PathBuf,
    pub faults: Arc<Faults>,
    pub renewals: Arc<Renewals>,
    pub doorman: Arc<GitDoorman>,
    /// Takes what the agents ask for.
    pub desk: Arc<Desk>,
    pub proxy: Helper,
    /// The tents that are served or about to be, by name. There is no map once the daemon is ending.
    pub tents: Mutex<Option<HashMap<Vec<u8>, Arc<ServedTent>>>>,
}

/// A tent that the daemon serves or is about to serve.
pub(super) struct ServedTent {
    name: Vec<u8>,
    /// What those that serve the tent are told of it, until they are.
    untold: Mutex<Option<Untold>>,
    /// The login of each entry of the tent, where the entry has one that is renewed.
    logins: Vec<Option<LoginPlace>>,
    maker: Arc<HeldProcess>,
    /// Whether the tent is served, once that is known.
    outcome: OnceLock<Result<(), NotServed>>,
}

/// What the doorman, the desk and the proxy are told of a tent.
struct Untold {
    socket_folder: PathBuf,
    to_doorman: crate::doors::git_door::doorman::serve::Tent,
    to_desk: crate::ask::serve::Tent,
    to_proxy: Network,
}

impl Serving {
    fn lock_tents(&self) -> MutexGuard<'_, Option<HashMap<Vec<u8>, Arc<ServedTent>>>> {
        self.tents.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Serves the camp's live tents, all at once, and writes in the file of faults which of them cannot be served.
    /// The error says why the daemon cannot go on.
    pub fn serve_live_tents(self: &Arc<Self>) -> Result<(), Vec<u8>> {
        let held = self.camps.hold_tents(&self.camp_folder);
        let (tents, failures) = held.map_err(|failure| failure.text())?;
        let mut unserved: Vec<Vec<u8>> = failures.iter().map(|failure| failure.text()).collect();
        // The first tent that is served can ask for a command before the last one is.
        for tent in &tents {
            self.doorman
                .know(tent.name.as_bytes(), &tent.list, &tent.maker);
        }
        thread::scope(|scope| {
            let mut asking = Vec::new();
            for tent in tents {
                let name = tent.name.clone();
                let serve = || self.faults.watch(|| self.serve(tent));
                match thread::Builder::new().spawn_scoped(scope, serve) {
                    Ok(thread) => asking.push((name, thread)),
                    Err(error) => unserved.push(error.to_string().into_bytes()),
                }
            }
            for (name, thread) in asking {
                // A panic in the thread has ended the process.
                if let Ok(Err(NotServed::Because(reason))) = thread.join() {
                    unserved.push([b"the tent ", name.as_bytes(), b": ", &reason].concat());
                }
            }
        });
        if self.proxy.is_called_off() {
            return Err(b"it was asked to end".to_vec());
        }
        if let Some(reason) = self.proxy.failure() {
            return Err(super::proxy_failed(&reason));
        }
        if !unserved.is_empty() {
            let start = b"some live tents have no network, and must be started again: ";
            self.faults
                .write(&[start.as_slice(), &unserved.join(&b'\n')].concat());
        }
        Ok(())
    }

    /// Serves the live tent with the name, and returns once it is served. One that is served already stays so.
    pub fn serve_named(self: &Arc<Self>, name: &OsStr) -> Result<(), NotServed> {
        let held = self.camps.hold_tent(&self.camp_folder, name);
        self.serve(held.map_err(|failure| NotServed::Because(failure.text()))?)
    }

    /// Serves the tent until it ends, and returns once it is served or cannot be.
    /// Every call for the same tent has the same result.
    fn serve(self: &Arc<Self>, held: HeldTent) -> Result<(), NotServed> {
        let tent = self.begin(held)?;
        tent.outcome.get_or_init(|| self.complete(&tent)).clone()
    }

    /// Records the tent as one that is about to be served, and returns the record that there is when it has one.
    fn begin(&self, held: HeldTent) -> Result<Arc<ServedTent>, NotServed> {
        let name = held.name.as_bytes().to_vec();
        let mut tents = self.lock_tents();
        let tents = tents.as_mut().ok_or(NotServed::Ending)?;
        if let Some(tent) = tents.get(&name) {
            return Ok(Arc::clone(tent));
        }
        // Before anything that can fail, so that what the tent holds counts also when it is not served.
        self.doorman.know(&name, &held.list, &held.maker);
        let logins = LoginPlace::of_entries(&held.list);
        let to_doorman = self
            .doorman
            .describe(&name, &held.list, held.bwrap, held.git);
        let tent = Arc::new(ServedTent {
            name: name.clone(),
            untold: Mutex::new(Some(Untold {
                socket_folder: held.socket_folder,
                to_doorman: to_doorman.map_err(NotServed::Because)?,
                to_desk: crate::ask::serve::Tent::new(&name, &held.list),
                to_proxy: Network::from(held.list),
            })),
            logins,
            maker: held.maker,
            outcome: OnceLock::new(),
        });
        if let Err(error) = self.renewals.use_for(&name, &tent.logins) {
            self.renewals.release(&name);
            return Err(no_thread(error));
        }
        tents.insert(name, Arc::clone(&tent));
        Ok(tent)
    }

    /// Has the tent served, and has it forgotten when it ends. After an error it is not served.
    fn complete(self: &Arc<Self>, tent: &Arc<ServedTent>) -> Result<(), NotServed> {
        let served = self.tell_of(tent);
        let mut tents = self.lock_tents();
        let is_called_off = self.proxy.is_called_off();
        // A daemon that is ending closes every tent that it has a record of.
        let Some(known) = tents.as_mut().filter(|_| !is_called_off) else {
            return Err(NotServed::Ending);
        };
        let watched = served.and_then(|()| {
            let (all, watched) = (Arc::clone(self), Arc::clone(tent));
            let started = self.faults.spawn(move || all.forget_when_ended(&watched));
            started.map(drop).map_err(no_thread)
        });
        if watched.is_err() {
            known.remove(&tent.name);
            drop(tents);
            self.let_go_of(tent);
        }
        watched
    }

    /// Has the doorman, the desk and the proxy serve the tent, and looks whether it still lives then.
    fn tell_of(&self, tent: &ServedTent) -> Result<(), NotServed> {
        let mut untold = tent.untold.lock().unwrap_or_else(PoisonError::into_inner);
        let told = untold.take().expect("a tent is told of once");
        drop(untold);
        self.doorman
            .serve(told.to_doorman, &told.socket_folder)
            .map_err(NotServed::Because)?;
        self.desk
            .serve(told.to_desk, &told.socket_folder)
            .map_err(NotServed::Because)?;
        self.proxy
            .serve(&tent.name, &told.socket_folder, &told.to_proxy)?;
        match tent.maker.has_ended() {
            Ok(false) => Ok(()),
            Ok(true) => Err(NotServed::Ended),
            Err(error) => Err(NotServed::Because(error.to_string().into_bytes())),
        }
    }

    /// Waits for the end of a tent that is served, and stops serving it.
    fn forget_when_ended(&self, tent: &ServedTent) {
        if let Err(error) = tent.maker.wait_for_end() {
            let words = format!("a tent lost its network: {error}");
            self.faults.write(words.as_bytes());
        }
        let mut tents = self.lock_tents();
        // A daemon that is ending stops serving every tent by itself.
        let Some(known) = tents.as_mut() else {
            return;
        };
        known.remove(&tent.name);
        drop(tents);
        self.let_go_of(tent);
    }

    /// Has nothing serve the tent any longer.
    fn let_go_of(&self, tent: &ServedTent) {
        self.renewals.release(&tent.name);
        self.doorman.forget(&tent.name);
        self.desk.forget(&tent.name);
        self.proxy.forget(&tent.name);
    }

    /// Does what the proxy asks. The error says why it may not ask that.
    pub fn hear(self: &Arc<Self>, asked: Asked) -> Result<(), Vec<u8>> {
        match asked {
            Asked::Report(words) => {
                self.faults.write(&words);
                Ok(())
            }
            Asked::Wait {
                number,
                tent,
                entry,
            } => self.wait_for_login(number, &tent, entry),
        }
    }

    /// Has the proxy told when the login of the entry of the tent is renewed, in an answer with the number.
    fn wait_for_login(
        self: &Arc<Self>,
        number: u64,
        name: &[u8],
        entry: usize,
    ) -> Result<(), Vec<u8>> {
        let all = Arc::clone(self);
        let answer = Box::new(move |outcome| all.proxy.answer_wait(number, outcome));
        let tent = self
            .lock_tents()
            .as_ref()
            .and_then(|tents| tents.get(name).cloned());
        let unasked = match tent {
            None => answer,
            Some(tent) => {
                let words = b"it asked about an entry that the tent has not";
                let login = tent.logins.get(entry).ok_or(words)?;
                let words = b"it asked about an entry without a login that is renewed";
                let login = login.as_ref().ok_or(words)?;
                match self.renewals.ask(name, login, answer) {
                    Ok(()) => return Ok(()),
                    Err(answer) => answer,
                }
            }
        };
        // The question can have been on its way when the tent ended.
        // The proxy is answered on another thread, since this one must go on reading what it says.
        // Without a thread it gets no answer, as when a request is cut off.
        let _ = self.faults.spawn(move || unasked(Outcome::StillRenewing));
        Ok(())
    }

    /// Stops serving every tent, and returns when the proxy is gone and git is stopped, or `longest` has passed.
    /// The proxy is killed when it takes longer.
    pub fn end(&self, longest: Duration) {
        let by = Instant::now() + longest;
        self.proxy.call_off();
        *self.lock_tents() = None;
        self.desk.close();
        let commands = self.doorman.stop();
        self.proxy.end(by);
        commands.wait_until(by);
    }
}

/// Returns why a tent is not served when no thread can be started for it.
fn no_thread(error: io::Error) -> NotServed {
    NotServed::Because(format!("no thread can be started for the tent: {error}").into_bytes())
}
