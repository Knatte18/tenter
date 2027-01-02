//! Finds the checkout that a command works in, and judges by the tent's list whether the doorman may change it.

use std::ffi::OsStr;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use crate::finished::{Kind, List, Place, Repository};
use crate::list::{FullPath, is_covered};
use crate::look_up::{as_path, clean, join, look_up, parent};
use crate::repositories::{Checkout, around, path_in_git_file, path_in_record};

/// What ends a refusal about something that has changed since the tent was started.
pub(super) const NEW_TENT_ADVICE: &str = "someone outside must look at it and start a new tent";

/// Returns the checkout that `folder` lies in, by the finished list of a tent in its JSON form.
/// It refuses one that the list does not let the agent change, and one that is no longer as the list says.
/// The words of a refusal hold the bytes of paths as they are, so it is not safe to print.
pub fn find_checkout(list: &[u8], folder: &[u8]) -> Result<Checkout, Vec<u8>> {
    find_in(&super::read_list(list)?, folder)
}

/// Does what `find_checkout` does, with a list that is read already.
pub(crate) fn find_in(list: &List, folder: &[u8]) -> Result<Checkout, Vec<u8>> {
    // What the agent asks about may be closed to it, so the answer is the same whether it is there or not.
    let unknown = || {
        words(&[
            folder,
            b" lies in no repository that was there when this tent started",
        ])
    };
    // A .. or a link would let the answer tell whether the names before it are there.
    if !folder.starts_with(b"/") || clean(folder).as_os_str().as_bytes() != folder {
        return Err(unknown());
    }
    match look_up(as_path(folder)) {
        Ok(found) if found.exists && found.path == folder => {}
        _ => return Err(unknown()),
    }
    if !list
        .decide(folder)
        .is_some_and(|place| place.kind.is_readable())
    {
        return Err(unknown());
    }
    refuse_set_apart(list, folder)?;
    let listed = list
        .repositories
        .iter()
        .filter_map(|one| Some((one.folder.as_ref()?, one)))
        .filter(|(top, _)| top.covers(folder))
        .max_by_key(|(top, _)| top.as_bytes().len());
    let Some((top, listed)) = listed else {
        return Err(unknown());
    };
    judge_places(list, top, listed)?;
    let checkout = Checkout {
        folder: Some(top.as_path().to_path_buf()),
        git_folder: listed.git_folder.as_path().to_path_buf(),
        common_folder: listed.common_folder.as_path().to_path_buf(),
    };
    check_folder(&checkout, top.as_bytes(), folder)?;
    Ok(checkout)
}

/// Refuses a folder below a `.git` file that writes a path into a git folder of the list,
/// unless the list has the folder around that file as a checkout,
/// or the path is that of a submodule or of a worktree's record that names the file.
/// What it answers depends only on what the tent can see.
fn refuse_set_apart(list: &List, folder: &[u8]) -> Result<(), Vec<u8>> {
    let is_readable = |path: &[u8]| {
        let place = list.decide(path);
        place.is_some_and(|place| place.kind.is_readable())
    };
    let holder = as_path(folder)
        .ancestors()
        .find(|around| fs::symlink_metadata(around.join(".git")).is_ok())
        .filter(|holder| {
            let holder = holder.as_os_str().as_bytes();
            is_readable(holder) && is_readable(&join(holder, b".git"))
        });
    let Some(holder) = holder else {
        return Ok(());
    };
    let is_listed = list.repositories.iter().any(|one| {
        let top = one.folder.as_ref();
        top.is_some_and(|top| top.as_path() == holder)
    });
    if is_listed {
        return Ok(());
    }
    let Some(written) = path_in_git_file(holder) else {
        return Ok(());
    };
    // The path is read as text, since looking it up would tell what is there outside the tent.
    let named = clean(written.as_os_str().as_bytes());
    let git_folder = list
        .repositories
        .iter()
        .map(|one| one.git_folder.as_bytes())
        .filter(|own| is_covered(named.as_os_str().as_bytes(), own) && is_readable(own))
        .max_by_key(|own| own.len());
    let Some(git_folder) = git_folder else {
        return Ok(());
    };
    // One made since the tent started gets the advice to start a new tent.
    if is_submodule_or_worktree(list, &named, as_path(git_folder), holder) {
        return Ok(());
    }
    Err(words(&[
        &join(holder.as_os_str().as_bytes(), b".git"),
        b" leads to the git folder ",
        git_folder,
        b", and the git doorman follows no such file, since an agent can make one: \
          have the command run outside the tent",
    ]))
}

/// Reports whether `named`, which lies in `git_folder`, is the git folder of a submodule,
/// or the record of a worktree whose `.git` file lies in `holder`.
/// A record behind a link, or one that the list does not let the agent read, counts as none.
fn is_submodule_or_worktree(list: &List, named: &Path, git_folder: &Path, holder: &Path) -> bool {
    let below = named.strip_prefix(git_folder).ok();
    let is_submodule = below.is_some_and(|below| {
        let mut above = below.components().rev().skip(1);
        above.any(|part| part.as_os_str() == "modules")
    });
    let bytes = named.as_os_str().as_bytes();
    // The record is read outside the tent, so a link on the way to it could lead anywhere.
    let is_record = named.parent() == Some(git_folder.join("worktrees").as_path())
        && look_up(named).is_ok_and(|found| found.exists && found.path == bytes)
        && list
            .decide(&join(bytes, b"gitdir"))
            .is_some_and(|place| place.kind.is_readable())
        && path_in_record(named)
            .is_some_and(|written| clean(written.as_os_str().as_bytes()) == holder.join(".git"));
    is_submodule || is_record
}

/// Refuses a checkout whose files the agent may not change, or whose git folder is not locked.
fn judge_places(list: &List, top: &FullPath, listed: &Repository) -> Result<(), Vec<u8>> {
    let around_top = list.decide(top.as_bytes());
    if around_top.is_none_or(|place| place.kind != Kind::Write) {
        let reason = if listed.narrowed_by_write {
            b"tenter run --write does not name it".to_vec()
        } else if let Some(place) = around_top.filter(|place| place.decider.is_some()) {
            words(&[&decider_text(place), b" decides"])
        } else {
            b"no line of the policy opens it for writing".to_vec()
        };
        return Err(words(&[
            top.as_bytes(),
            b" is not open for writing in this tent: ",
            &reason,
        ]));
    }
    let git_file = list.decide(&join(top.as_bytes(), b".git"));
    if git_file.is_none_or(|place| place.kind != Kind::Locked) {
        let path = git_file.map_or(&b""[..], |place| place.path.as_bytes());
        return Err(words(&[
            path,
            b" is not locked in this tent, so the git doorman does not use it",
        ]));
    }
    for folder in [&listed.git_folder, &listed.common_folder] {
        let folder = folder.as_bytes();
        let start: &[u8] = b"the git folder ";
        match list.decide(folder) {
            None => {
                return Err(words(&[
                    start,
                    folder,
                    b" is not open in this tent: no line of the policy opens it",
                ]));
            }
            Some(place) if !place.kind.is_readable() => {
                return Err(words(&[
                    start,
                    folder,
                    b" is not open in this tent: ",
                    &decider_text(place),
                    b" decides",
                ]));
            }
            Some(place) if place.kind == Kind::Write => {
                return Err(words(&[
                    start,
                    folder,
                    b" is open for writing in this tent, so the git doorman does not use it: ",
                    &decider_text(place),
                    b" decides",
                ]));
            }
            Some(_) => {}
        }
    }
    Ok(())
}

/// Refuses a folder that lies in another repository than `checkout`, and a checkout that has changed.
fn check_folder(checkout: &Checkout, top: &[u8], folder: &[u8]) -> Result<(), Vec<u8>> {
    for own in [&checkout.git_folder, &checkout.common_folder] {
        let own = own.as_os_str().as_bytes();
        if is_covered(own, top) && is_covered(folder, own) {
            return Err(words(&[folder, b" lies in a git folder"]));
        }
    }
    let mut inner = folder;
    while inner != top {
        let git_file = join(inner, b".git");
        let about = fs::symlink_metadata(as_path(&git_file));
        if !about.is_err_and(|error| error.kind() == ErrorKind::NotFound) {
            return Err(words(&[
                &git_file,
                b" was not known as a repository when this tent started: ",
                NEW_TENT_ADVICE.as_bytes(),
            ]));
        }
        inner = parent(inner);
    }
    if around(Path::new(OsStr::from_bytes(folder))).as_ref() != Some(checkout) {
        return Err(words(&[
            b"the repository in ",
            top,
            b" is not the one that was there when this tent started: ",
            NEW_TENT_ADVICE.as_bytes(),
        ]));
    }
    Ok(())
}

/// Returns the words that name the line that decided a place, or tenter itself for a rule of its own.
pub(super) fn decider_text(decided: &Place) -> Vec<u8> {
    match &decided.decider {
        None => b"tenter's own rule".to_vec(),
        Some(position) => words(&[
            position.file.as_bytes(),
            format!(":{}", position.line).as_bytes(),
        ]),
    }
}

/// Returns the parts as one text.
fn words(parts: &[&[u8]]) -> Vec<u8> {
    parts.concat()
}
