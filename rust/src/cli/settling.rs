//! Shows the logins, the commands for outside and the addresses to push to that are new or changed,
//! asks whether the tents may use them,
//! and names the live tents that keep a login from being renewed or whose git the git doorman no longer answers.

use std::path::Path;

use super::ask::ask;
use super::output::{tell, warn};
use super::unread;
use crate::camp::Camps;
use crate::doors::git_door::table::joined;
use crate::finished::{Agreement, OutsideCommand, PushAddress, WrittenLogin};
use crate::list::FullPath;
use crate::refusal::Refusal;

/// Shows what has changed, which `settled` does not hold as it is.
pub fn show(changed: &Agreement, settled: &Agreement) {
    for login in &changed.logins {
        let before = settled
            .logins
            .iter()
            .find(|before| before.file == login.file && before.address == login.address);
        let title: [&[u8]; 5] = [
            b"the login for ",
            login.address.as_bytes(),
            b" in ",
            login.file.as_bytes(),
            b" is ",
        ];
        show_one(&title.concat(), &lines_of(login), before.map(lines_of));
    }
    for command in &changed.outside {
        let before = settled
            .outside
            .iter()
            .find(|before| before.file == command.file && before.name == command.name);
        let title: [&[u8]; 5] = [
            b"the command ",
            command.name.as_bytes(),
            b" in ",
            command.file.as_bytes(),
            b", which runs outside the tents with all your rights, is ",
        ];
        let before = before.map(lines_of_command);
        show_one(&title.concat(), &lines_of_command(command), before);
    }
    for push in &changed.pushes {
        let before = settled
            .pushes
            .iter()
            .find(|before| before.repository == push.repository);
        let title: [&[u8]; 3] = [
            b"the address that an agent can push to from ",
            push.repository.as_bytes(),
            b", with your login, is ",
        ];
        let line_of = |push: &PushAddress| vec![[b"address: ", push.address.as_bytes()].concat()];
        show_one(&title.concat(), &line_of(push), before.map(line_of));
    }
}

/// Shows the title, whether what it names is new, its lines, and which of those before it has no longer.
fn show_one(title: &[u8], lines: &[Vec<u8>], before: Option<Vec<Vec<u8>>>) {
    let state: &[u8] = if before.is_some() {
        b"changed:"
    } else {
        b"new:"
    };
    tell(&[title, state].concat());
    for line in lines {
        tell(&[b"  ", line.as_slice()].concat());
    }
    let gone = before.unwrap_or_default();
    for line in gone.iter().filter(|line| !lines.contains(line)) {
        tell(&[b"  no longer ", line.as_slice()].concat());
    }
}

/// Returns all that is settled about a login, as lines to show.
fn lines_of(login: &WrittenLogin) -> Vec<Vec<u8>> {
    let rules = login.rules.iter().map(|rule| rule.as_bytes().to_vec());
    let variables = login.environment.iter();
    let variables = variables.map(|variable| [b"env: ", variable.as_bytes()].concat());
    rules.chain(variables).collect()
}

/// Returns all that is settled about a command for outside, as lines to show.
fn lines_of_command(command: &OutsideCommand) -> Vec<Vec<u8>> {
    let program = command.program.as_ref();
    let program = program.map_or(b"not found".as_slice(), FullPath::as_bytes);
    let kind: &[u8] = if command.takes_arguments {
        b"doorman: "
    } else {
        b"command: "
    };
    let mut lines = vec![
        [kind, command.line().as_slice()].concat(),
        [b"program: ", program].concat(),
    ];
    if command.is_git_doorman() {
        lines.push(
            b"it takes the place of tenter's own doorman for git: \
              tenter then checks nothing of what a git command that goes out does"
                .to_vec(),
        );
    }
    lines
}

/// Returns the words for what the agreement holds.
fn word_for(agreement: &Agreement) -> String {
    let kinds = [
        (agreement.logins.is_empty(), "logins"),
        (agreement.outside.is_empty(), "commands"),
        (agreement.pushes.is_empty(), "addresses"),
    ];
    let held = kinds.iter().filter(|(is_empty, _)| !is_empty);
    let held: Vec<&str> = held.map(|(_, word)| *word).collect();
    joined(&held, "and")
}

/// Returns the refusal for what was shown and needs a yes, when there is no terminal to ask in.
pub fn refuse_unasked(changed: &Agreement) -> Refusal {
    let what = word_for(changed);
    Refusal::new(format!(
        "the {what} above are not settled, and there is no terminal to ask in: \
         run tenter up --yes to settle them"
    ))
}

/// Asks in the terminal whether what was shown is to be used. Every answer but a yes is a refusal.
pub fn ask_to_settle(changed: &Agreement) -> Result<(), Refusal> {
    let what = word_for(changed);
    if ask(&format!("tenter: let the tents use these {what}?"))? {
        return Ok(());
    }
    Err(Refusal::new(
        "nothing was settled or started, since the answer was not y",
    ))
}

/// Names each live tent of the camp of the `_tenter` folder that has a login which `agreement` does not hold as it is.
/// It does the same for a command for outside,
/// and for a tent that has lost commands of git because the git doorman no longer answers it.
/// It also names each live tent of any camp that does not say where its agent can write.
pub fn note_old_tents(
    camps: &Camps,
    tenter_folder: &Path,
    agreement: &Agreement,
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
        if list.has_lost_git_doorman()
            && (!list.knows_git_commands() || !list.git_commands.is_empty())
        {
            let reason = b", was made by an older version of tenter, \
                so the commands of its git door fail until you start it again";
            warn(&[tent.name.as_slice(), reason].concat());
        }
        let mut logins = list.logins.iter();
        if let Some(old) = logins.find(|login| !agreement.logins.contains(login)) {
            let words: [&[u8]; 4] = [
                &tent.name,
                b", still has the old login for ",
                old.address.as_bytes(),
                b" until you start it again, \
                  and that login is not renewed until a tent with the new one runs",
            ];
            warn(&words.concat());
        }
        let mut commands = list.outside.iter();
        if let Some(old) = commands.find(|command| !agreement.outside.contains(command)) {
            let words: [&[u8]; 4] = [
                &tent.name,
                b", cannot run the command ",
                old.name.as_bytes(),
                b" until you start it again, since that is no longer settled as the tent has it",
            ];
            warn(&words.concat());
        }
    }
    for tent in silent {
        let reason = b", does not say where its agent can write, \
            so no login is renewed and nothing is pushed while it lives: start it again";
        warn(&[tent.description.as_slice(), reason].concat());
    }
    Ok(())
}
