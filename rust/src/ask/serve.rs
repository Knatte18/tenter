//! Takes the proposals of the tents of one camp, as a part of its daemon: it listens on a socket of each tent,
//! and answers what comes there until the tent has ended.

use std::collections::HashMap;
use std::io::{self, PipeReader, PipeWriter};
use std::os::fd::AsFd;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

use super::request::{Answer, Request, SOCKET_NAME};
use super::{Bounds, Line, Proposal, Proposals};
use crate::doors::git_door::doorman::failure;
use crate::doors::git_door::doorman::waiting::Ends;
use crate::faults::{Faults, catch};
use crate::finished::List;
use crate::list::FullPath;
use crate::listening::{Arriving, listen, next_connection, reply};

/// What takes the proposals of the tents of one camp.
pub(crate) struct Desk {
    /// Is locked while one proposal is added.
    proposals: Mutex<Proposals>,
    faults: Arc<Faults>,
    /// What ends the thread of each served tent when it is dropped, by the name of the tent.
    /// There is no map once the desk is closed.
    tents: Mutex<Option<HashMap<Vec<u8>, PipeWriter>>>,
}

/// What the desk knows of a tent.
pub(crate) struct Tent {
    name: Vec<u8>,
    /// The folder that the tent was started in.
    folder: FullPath,
    bounds: Bounds,
}

impl Tent {
    /// Returns the tent with the name and the finished list.
    pub fn new(name: &[u8], list: &List) -> Self {
        Self {
            name: name.to_vec(),
            folder: list.start_folder.clone(),
            bounds: Bounds::of(list),
        }
    }
}

impl Desk {
    /// Returns the desk that keeps proposals in the `.tenter` folder with the path, and that serves no tent yet.
    pub fn new(records: PathBuf, faults: &Arc<Faults>) -> Arc<Self> {
        Arc::new(Self {
            proposals: Mutex::new(Proposals::in_records(records)),
            faults: Arc::clone(faults),
            tents: Mutex::new(Some(HashMap::new())),
        })
    }

    fn lock_tents(&self) -> MutexGuard<'_, Option<HashMap<Vec<u8>, PipeWriter>>> {
        self.tents.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Takes the proposals of the tent until it is forgotten or the desk is closed.
    /// The tent must not be served already.
    pub fn serve(self: &Arc<Self>, tent: Tent, socket_folder: &Path) -> Result<(), Vec<u8>> {
        let listener = listen(socket_folder, SOCKET_NAME)?;
        let failed = |error: io::Error| failure("serve", socket_folder, error);
        let (ended, ends_it) = io::pipe().map_err(failed)?;
        let mut tents = self.lock_tents();
        let served = tents
            .as_mut()
            .ok_or(b"the camp takes no more proposals".as_slice())?;
        let name = tent.name.clone();
        let desk = Arc::clone(self);
        self.faults
            .spawn(move || desk.take_connections(&tent, &listener, &ended))
            .map_err(failed)?;
        served.insert(name, ends_it);
        Ok(())
    }

    /// Takes no more proposals of the tent with the name.
    pub fn forget(&self, name: &[u8]) {
        if let Some(served) = self.lock_tents().as_mut() {
            served.remove(name);
        }
    }

    /// Takes no more proposals of any tent.
    pub fn close(&self) {
        *self.lock_tents() = None;
    }

    /// Answers the connections to the tent's socket one after the other, until the tent has ended.
    fn take_connections(&self, tent: &Tent, listener: &UnixListener, ended: &PipeReader) {
        let ends = Ends {
            tent: Some(ended.as_fd()),
            ..Ends::default()
        };
        while let Some(connection) = next_connection(listener, &ends) {
            let outcome = catch(|| self.take(tent, &connection, &ends)).unwrap_or_else(|place| {
                let words = format!("a proposal was cut off, since tenter has a fault: {place}");
                self.faults.write(words.as_bytes());
                Err("tenter has a fault, which .tenter outside the tent tells about".to_owned())
            });
            reply(connection, &Answer::from(outcome), &ends);
        }
    }

    /// Keeps the proposal that comes on the connection, and returns its number, or why it is refused.
    fn take(&self, tent: &Tent, connection: &UnixStream, ends: &Ends) -> Result<u64, String> {
        let request = Request::read(Arriving::on(connection, ends))?;
        let line = Line::new(&request.key, &request.value)?;
        tent.bounds.check(&line)?;
        if let Some(words) = tent.bounds.opened_already(&line) {
            return Err(format!("{} {words}", line.value()));
        }
        let proposal = Proposal::new(line, &request.reason, tent.folder.clone())?;
        let proposals = self
            .proposals
            .lock()
            .unwrap_or_else(PoisonError::into_inner);
        proposals.add(&tent.name, &proposal)
    }
}
