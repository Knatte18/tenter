//! Tells which lines of the policy, the packs and the files put in a tent have changed since the last tent.

use std::collections::BTreeSet;
use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use super::output::{readable, tell};
use super::unread;
use crate::camp::{Files, lock_records, read_last, records_folder, replace_last};
use crate::camp_path::POLICY_NAME;
use crate::list::Text;
use crate::refusal::Refusal;

/// The most bytes that a file put in a tent can hold for its changed lines to be printed.
/// A policy or a pack can hold as much.
const MAX_SHOWN_SIZE: usize = 1 << 20;

/// The most pairs of lines that are compared to find the fewest changed ones.
const MOST_PAIRS: usize = 4 << 20;

/// Prints the lines in which the files differ from those of the last tent, and keeps them as those of the last tent.
/// The files are named by their paths in the `_tenter` folder, and hold none of the packs in `without`.
/// What is kept of those packs stays as it is, and nothing is printed about them.
/// When the first tent of all is made without a pack, the first tent that has the pack prints nothing about it.
pub fn note_changes(
    tenter_folder: &Path,
    mut files: Files,
    without: &[Text],
) -> Result<(), Refusal> {
    let _lock = lock_records(tenter_folder).map_err(|failure| unread(&failure))?;
    let records = records_folder(tenter_folder);
    let before = read_last(&records).map_err(|failure| {
        let reason = readable(&failure.text());
        Refusal::because("the copy of the last policy cannot be read", reason)
    })?;
    if let Some(mut before) = before {
        for (name, content) in &before {
            // A mark stays until a tent has files of its pack.
            let is_kept = match name.strip_prefix(UNSEEN) {
                Some(pack) => !files.keys().any(|file| is_of_pack(file, pack)),
                None => without.iter().any(|pack| is_of_pack(name, pack.as_bytes())),
            };
            if is_kept {
                files.insert(name.clone(), content.clone());
            }
        }
        if before == files {
            return Ok(());
        }
        take_first_seen(&mut before, &files);
        print_changes(tenter_folder, &before, &files);
    } else {
        files.extend(without.iter().map(|pack| (unseen_mark(pack), Vec::new())));
    }
    replace_last(&records, &files).map_err(|failure| unread(&failure))
}

/// What the path of a mark in the copy begins with. A mark is an empty file with the name of a pack
/// that no tent has had.
const UNSEEN: &[u8] = b"unseen/";

/// Returns the path in the copy of the pack's mark.
fn unseen_mark(pack: &Text) -> Vec<u8> {
    [UNSEEN, pack.as_bytes()].concat()
}

/// Takes from `before` the marks that `after` no longer has,
/// and gives it the files that `after` has of their packs.
fn take_first_seen(before: &mut Files, after: &Files) {
    let gone = before.keys().filter(|&name| !after.contains_key(name));
    let seen: Vec<Vec<u8>> = gone
        .filter_map(|name| name.strip_prefix(UNSEEN))
        .map(<[u8]>::to_vec)
        .collect();
    for pack in seen {
        before.remove(&[UNSEEN, &pack].concat());
        let its_files = after.iter().filter(|(name, _)| is_of_pack(name, &pack));
        before.extend(its_files.map(|(name, content)| (name.clone(), content.clone())));
    }
}

/// Reports whether the path in the `_tenter` folder is that of the pack's file, or of a file in the pack's folder.
fn is_of_pack(name: &[u8], pack: &[u8]) -> bool {
    let inner = name.strip_prefix(b"packs/");
    let rest = inner.and_then(|inner| inner.strip_prefix(pack));
    rest.is_some_and(|rest| rest == b".yaml" || rest.starts_with(b"/"))
}

/// Names each file that differs between the two, with the lines that do.
fn print_changes(tenter_folder: &Path, before: &Files, after: &Files) {
    let names: BTreeSet<&Vec<u8>> = before.keys().chain(after.keys()).collect();
    for name in names {
        let content = |files: &Files| files.get(name).cloned().unwrap_or_default();
        let (old, new) = (content(before), content(after));
        if old == new {
            continue;
        }
        let file = tenter_folder.join(OsStr::from_bytes(name));
        let file = file.as_os_str().as_bytes();
        if is_ready_made(name) && !(can_be_shown(&old) && can_be_shown(&new)) {
            // A ready-made file can hold anything, and need not have lines that can be shown.
            let words: [&[u8]; 3] = [
                b"since the last tent, the file ",
                file,
                b", which is put in the tent, has changed",
            ];
            tell(&words.concat());
            continue;
        }
        let start = b"since the last tent, these lines of ";
        tell(&[start.as_slice(), file, b" have changed:"].concat());
        for line in changed_lines(&lines_of(&old), &lines_of(&new)) {
            let start = format!("  {}{}: ", line.mark, line.number);
            let text = line.text.strip_suffix(b"\n").unwrap_or(line.text);
            tell(&[start.as_bytes(), text].concat());
        }
    }
}

/// Reports whether the file with the path in the `_tenter` folder is one that is put in tents,
/// and neither the policy nor a pack.
fn is_ready_made(name: &[u8]) -> bool {
    let pack = name.strip_prefix(b"packs/");
    name != POLICY_NAME && pack.is_none_or(|inner| inner.contains(&b'/'))
}

/// Reports whether the content is text in UTF-8 that is short enough to print the lines of.
fn can_be_shown(content: &[u8]) -> bool {
    content.len() <= MAX_SHOWN_SIZE && std::str::from_utf8(content).is_ok()
}

/// Returns the lines of the content, each with its line break.
fn lines_of(content: &[u8]) -> Vec<&[u8]> {
    content.split_inclusive(|&byte| byte == b'\n').collect()
}

/// A line that only one of two files has.
struct ChangedLine<'a> {
    /// `-` for a line that is gone, and `+` for a new one.
    mark: char,
    /// The number of the line in the file that has it, counted from 1.
    number: usize,
    text: &'a [u8],
}

/// Returns the lines to take from `before`, and to add, to get `after`. A line that has moved is both.
fn changed_lines<'a>(before: &[&'a [u8]], after: &[&'a [u8]]) -> Vec<ChangedLine<'a>> {
    let same = |(one, other): &(&&[u8], &&[u8])| one == other;
    let start = before.iter().zip(after).take_while(same).count();
    let (old, new) = (&before[start..], &after[start..]);
    let end = old.iter().rev().zip(new.iter().rev());
    let end = end.take_while(same).count();
    let (old, new) = (&old[..old.len() - end], &new[..new.len() - end]);
    let common = common_after(old, new);
    let mut changed = Vec::new();
    let (mut i, mut j) = (0, 0);
    while i < old.len() || j < new.len() {
        let are_both_left = i < old.len() && j < new.len();
        let takes_old = match &common {
            Some(_) if are_both_left && old[i] == new[j] => {
                i += 1;
                j += 1;
                continue;
            }
            Some(common) if are_both_left => common[i + 1][j] >= common[i][j + 1],
            // Without a table, all old lines go before all new ones.
            _ => i < old.len(),
        };
        let (mark, at, text) = if takes_old {
            i += 1;
            ('-', i, old[i - 1])
        } else {
            j += 1;
            ('+', j, new[j - 1])
        };
        changed.push(ChangedLine {
            mark,
            number: start + at,
            text,
        });
    }
    changed
}

/// Returns a table of how many lines, at most, the two have in common in the same order.
/// The entry at `i` and `j` counts from those lines to the ends, with the first line as 0.
/// There is none when the two are too long to compare that way.
fn common_after(before: &[&[u8]], after: &[&[u8]]) -> Option<Vec<Vec<u32>>> {
    if before.len() * after.len() > MOST_PAIRS {
        return None;
    }
    let mut common = vec![vec![0; after.len() + 1]; before.len() + 1];
    for i in (0..before.len()).rev() {
        for j in (0..after.len()).rev() {
            common[i][j] = if before[i] == after[j] {
                common[i + 1][j + 1] + 1
            } else {
                common[i + 1][j].max(common[i][j + 1])
            };
        }
    }
    Some(common)
}
