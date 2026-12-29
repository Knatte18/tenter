//! Chooses the live tent whose login says how a file is renewed.

use std::cmp::Reverse;

use super::Job;
use crate::camp::LiveTent;
use crate::finished::{List, Login, WrittenLogin};

/// What the live tents of a camp say about renewing a file.
pub struct Choice<'a> {
    /// The login of the newest tent that has the settled one, with the list of that tent.
    pub newest: Option<(&'a Login, &'a List)>,
    /// The words for each tent whose login for the file is not the settled one, the newest first.
    pub old: Vec<&'a [u8]>,
}

/// What a tent says about renewing a file.
enum Use<'a> {
    /// The tent has no login that is renewed in the file.
    None,
    /// The tent has such a login, but not as it is settled.
    Old,
    Settled(&'a Login),
}

/// Returns what the tents, which can be of any camp, say about the file of the job.
/// `settled` holds the settled logins of the job's camp, and every tent must have a list.
pub fn choose<'a>(
    job: &Job,
    tents: &'a [(&'a LiveTent, &'a List)],
    settled: &[WrittenLogin],
) -> Choice<'a> {
    let mut own: Vec<_> = tents
        .iter()
        .filter(|(tent, _)| tent.camp_folder == job.camp_folder)
        .collect();
    own.sort_by_key(|(tent, _)| Reverse((tent.started, tent.first_process_start)));
    let mut choice = Choice {
        newest: None,
        old: Vec::new(),
    };
    for (tent, list) in own {
        match use_of(job, list, settled) {
            Use::None => {}
            Use::Old => choice.old.push(&tent.description),
            Use::Settled(login) => {
                choice.newest.get_or_insert((login, list));
            }
        }
    }
    choice
}

/// Returns what the list says about the file of the job.
fn use_of<'a>(job: &Job, list: &'a List, settled: &[WrittenLogin]) -> Use<'a> {
    let mut found = Use::None;
    for entry in &list.entries {
        let Some(login) = entry.login.as_ref().filter(|login| job.is_for(login)) else {
            continue;
        };
        let port = format!(":{}", entry.port);
        let address = [entry.host.as_bytes(), port.as_bytes()].concat();
        let mut written = list
            .logins
            .iter()
            .filter(|one| one.address.as_bytes() == address)
            .peekable();
        if written.peek().is_some() && written.all(|one| settled.contains(one)) {
            return Use::Settled(login);
        }
        found = Use::Old;
    }
    found
}
