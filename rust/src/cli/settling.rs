//! Shows the logins that are new or changed, asks whether the tents may use them,
//! and names the live tents that keep a login from being renewed.

use std::path::Path;

use super::ask::ask;
use super::output::{tell, warn};
use super::unread;
use crate::camp::Camps;
use crate::finished::WrittenLogin;
use crate::refusal::Refusal;

/// Returns those of the logins that `known` does not hold as they are.
pub fn not_in<'a>(logins: &'a [WrittenLogin], known: &[WrittenLogin]) -> Vec<&'a WrittenLogin> {
    let logins = logins.iter();
    logins.filter(|login| !known.contains(login)).collect()
}

/// Shows the changed logins, which `settled` does not hold as they are.
pub fn show(changed: &[WrittenLogin], settled: &[WrittenLogin]) {
    for login in changed {
        let before = settled
            .iter()
            .find(|before| before.file == login.file && before.address == login.address);
        let state: &[u8] = if before.is_some() { b"changed" } else { b"new" };
        let title: [&[u8]; 6] = [
            b"the login for ",
            login.address.as_bytes(),
            b" in ",
            login.file.as_bytes(),
            b" is ",
            &[state, b":"].concat(),
        ];
        tell(&title.concat());
        let lines = lines_of(login);
        for line in &lines {
            tell(&[b"  ", line.as_slice()].concat());
        }
        let gone = before.map(lines_of).unwrap_or_default();
        for line in gone.iter().filter(|line| !lines.contains(line)) {
            tell(&[b"  no longer ", line.as_slice()].concat());
        }
    }
}

/// Returns all that is settled about a login, as lines to show.
fn lines_of(login: &WrittenLogin) -> Vec<Vec<u8>> {
    let rules = login.rules.iter().map(|rule| rule.as_bytes().to_vec());
    let variables = login.environment.iter();
    let variables = variables.map(|variable| [b"env: ", variable.as_bytes()].concat());
    rules.chain(variables).collect()
}

/// Returns the refusal for logins that were shown and need a yes, when there is no terminal to ask in.
pub fn refuse_unasked() -> Refusal {
    Refusal::new(
        "the logins above are not settled, and there is no terminal to ask in: \
         run tenter up --yes to settle them",
    )
}

/// Asks in the terminal whether the logins that were shown are to be used. Every answer but a yes is a refusal.
pub fn ask_to_settle() -> Result<(), Refusal> {
    if ask("tenter: let the tents use these logins?")? {
        return Ok(());
    }
    Err(Refusal::new(
        "nothing was settled or started, since the answer was not y",
    ))
}

/// Names each live tent of the camp of the `_tenter` folder that has a login which `logins` does not hold as it is.
/// It also names each live tent of any camp that does not say where its agent can write.
pub fn note_old_tents(
    camps: &Camps,
    tenter_folder: &Path,
    logins: &[WrittenLogin],
) -> Result<(), Refusal> {
    let own = camps.folder_of(tenter_folder);
    let tents = camps.live_tents().map_err(|failure| unread(&failure))?;
    let mut silent = Vec::new();
    for tent in &tents {
        let Some(list) = tent.list.as_ref().filter(|list| !list.widest.is_empty()) else {
            silent.push(tent);
            continue;
        };
        if tent.camp_folder != own {
            continue;
        }
        if let Some(old) = not_in(&list.logins, logins).first() {
            let words: [&[u8]; 4] = [
                &tent.name,
                b", still has the old login for ",
                old.address.as_bytes(),
                b" until you start it again, \
                  and that login is not renewed until a tent with the new one runs",
            ];
            warn(&words.concat());
        }
    }
    for tent in silent {
        let reason = b", does not say where its agent can write, \
            so no login is renewed while it lives: start it again";
        warn(&[tent.description.as_slice(), reason].concat());
    }
    Ok(())
}
