//! Does `tenter add`, which puts packs into the policy that is there.

use std::collections::BTreeSet;
use std::ffi::{OsStr, OsString};
use std::fs;
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use super::output::{readable, tell};
use super::sources::pack_folders;
use super::up::named_tenter_folder;
use super::{looked_up_folder, print, unread};
use crate::ask::{Change, NotChanged};
use crate::camp::{Camps, lock_records};
use crate::camp_path::{POLICY_NAME, Reason, read_ordinary_file};
use crate::doors::git_door::table::joined;
use crate::look_up::as_path;
use crate::packs::{Collection, DEFAULT_PACK};
use crate::policy::{AddedPacks, Policy, add_packs, is_pack_name, lines_with_packs, read_policy};
use crate::refusal::Refusal;

/// Puts the packs in the policy of the camp that covers the current folder,
/// or without such a camp in the one that a camp would be started from here.
/// What the policy says already stays as it is, and the user is told what was added and what was there.
pub fn add(camps: &Camps, given: &[OsString]) -> Result<(), Refusal> {
    let tenter_folder = policy_folder(camps)?;
    let names = known_packs(given, &tenter_folder)?;
    let names: Vec<&str> = names.iter().map(String::as_str).collect();
    let file = tenter_folder.join(OsStr::from_bytes(POLICY_NAME));
    let file_name = file.as_os_str().as_bytes();
    let refuse = |reason: &Reason| Refusal::new(readable(&reason.words()));

    let _lock = lock_records(&tenter_folder).map_err(|failure| unread(&failure))?;
    let old = read_ordinary_file(file_name).map_err(|reason| refuse(&reason))?;
    let added = add_packs(&old, &names);
    let content = added.as_ref().map_or(&old, |added| &added.content);
    let policy = read_policy(file_name, content).map_err(|error| refuse(&error.into()))?;
    let Some(added) = added else {
        return Err(unclear(file_name, &policy, &names));
    };
    tell_what_was_there(&added, file_name);
    if added.lines.is_empty() {
        tell(b"the policy was not changed");
        return Ok(());
    }
    Change::between(&file, old, added.content)
        .and_then(Change::make)
        .map_err(|reason| not_changed(file_name, &reason))?;
    let lines = added.lines.iter().map(|line| format!("+ {line}\n"));
    print(&lines.collect::<String>())?;
    let words: [&[u8]; 3] = [
        b"the lines above are now in ",
        file_name,
        b": read it before tenter up or the next tent, since a change holds from the next tent",
    ];
    tell(&words.concat());
    Ok(())
}

/// Returns the names of the packs that tenter ships and that a tent has only when its policy lists them.
pub(super) fn shipped_packs() -> Vec<&'static str> {
    let packs = Collection::shipped().0.into_iter().map(|pack| pack.name);
    packs.filter(|name| *name != DEFAULT_PACK).collect()
}

/// Returns the looked-up path of the `_tenter` folder whose policy is changed.
fn policy_folder(camps: &Camps) -> Result<PathBuf, Refusal> {
    let found = camps
        .find(&looked_up_folder()?)
        .map_err(|failure| unread(&failure))?;
    match found {
        Some(camp) => Ok(as_path(&camp.tenter_folder).to_path_buf()),
        None => named_tenter_folder(None),
    }
}

/// Returns the packs that were given, each once, and refuses a name that no pack has.
fn known_packs(given: &[OsString], tenter_folder: &Path) -> Result<Vec<String>, Refusal> {
    let packs = pack_folders(tenter_folder).packs;
    let own = own_packs(&packs)
        .map_err(|error| Refusal::because(&readable(packs.as_os_str().as_bytes()), error))?;
    let shipped = shipped_packs().into_iter().map(str::to_owned);
    let known: BTreeSet<String> = shipped.chain(own).collect();
    let mut names: Vec<String> = Vec::new();
    for name in given {
        if name == DEFAULT_PACK {
            return Err(Refusal::new(format!(
                "nothing was changed: the pack {DEFAULT_PACK} is in every tent without being listed"
            )));
        }
        let Some(known_name) = name.to_str().and_then(|name| known.get(name)) else {
            let name = readable(name.as_bytes());
            let all: Vec<&String> = known.iter().collect();
            return Err(Refusal::new(format!(
                "nothing was changed: there is no pack {name}, only {}",
                joined(&all, "and")
            )));
        };
        if !names.contains(known_name) {
            names.push(known_name.clone());
        }
    }
    Ok(names)
}

/// Returns the names of the packs in the folder that a policy can list, which are none when there is no folder.
fn own_packs(packs: &Path) -> io::Result<Vec<String>> {
    let entries = match fs::read_dir(packs) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Ok(Vec::new()),
        entries => entries?,
    };
    let mut names = Vec::new();
    for entry in entries {
        let path = entry?.path();
        let name = path.file_name().and_then(OsStr::to_str);
        let name = name.and_then(|name| name.strip_suffix(".yaml"));
        if let Some(name) = name.filter(|name| is_pack_name(name) && *name != DEFAULT_PACK)
            && path.is_file()
        {
            names.push(name.to_owned());
        }
    }
    Ok(names)
}

/// Tells the user what of the packs the policy, which has the path `file`, held already.
fn tell_what_was_there(added: &AddedPacks, file: &[u8]) {
    for pack in &added.listed {
        tell(&[file, b" lists the pack ", pack.as_bytes(), b" already"].concat());
    }
    if added.had_git_line {
        tell(&[file, b" has a line git already, which stays as it is"].concat());
    }
}

/// Returns the refusal for a policy that is written in a way that tenter does not change, with the lines to write.
fn unclear(file: &[u8], policy: &Policy, packs: &[&str]) -> Refusal {
    Refusal::new(format!(
        "{} was not changed, since tenter cannot be sure that the rest of it stays the same. \
         Write these lines in it yourself, each in place of a line with the same key. \
         In a policy in braces, they go inside the braces with a comma between them:\n{}",
        readable(file),
        lines_with_packs(policy, packs).join("\n")
    ))
}

/// Returns the refusal for a policy that could not be replaced by the new one.
fn not_changed(file: &[u8], reason: &NotChanged) -> Refusal {
    let why = match reason {
        NotChanged::Failed(error) => error.to_string(),
        _ => "it was saved meanwhile, so run tenter add again".to_owned(),
    };
    Refusal::new(format!("{} was not changed: {why}", readable(file)))
}
