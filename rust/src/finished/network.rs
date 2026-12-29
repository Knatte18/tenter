//! The part of a finished list that is about the network, which is all that the proxy is told of it.

use serde::Serialize;

use super::{Address, Entry, List};
use crate::list::{FullPath, Text};

/// What a finished list says about the network, and the folders that the network log names.
/// The variables that a login is renewed with are left out of the entries.
#[derive(Serialize)]
pub(crate) struct Network {
    start_folder: FullPath,
    project_folder: Text,
    network: Vec<Address>,
    every_address: bool,
    entries: Vec<Entry>,
    false_key: Option<Text>,
}

impl From<List> for Network {
    fn from(list: List) -> Self {
        let mut entries = list.entries;
        for login in entries.iter_mut().filter_map(|entry| entry.login.as_mut()) {
            login.renew_environment.clear();
        }
        Self {
            start_folder: list.start_folder,
            project_folder: list.project_folder,
            network: list.network,
            every_address: list.every_address,
            entries,
            false_key: list.false_key,
        }
    }
}
