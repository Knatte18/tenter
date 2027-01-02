//! Finds the folders of objects that a repository borrows from, and tells which of them a tent cannot read.

use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use super::Checkout;
use super::files::read_small_file;
use crate::finished::List;
use crate::look_up::{Found, as_path, clean, look_up};

/// How many times git goes on from a folder of objects to those that it borrows from.
const LONGEST_CHAIN: usize = 6;

/// The file of a folder of objects that names those it borrows from.
const ALTERNATES: &str = "info/alternates";

impl Checkout {
    /// Returns the folders of objects that the repository borrows from, each once,
    /// also those that a lender borrows from in its turn. One that is gone is left out.
    pub(crate) fn lenders(&self) -> Vec<Found> {
        let lenders = self.named_and_found_lenders().into_iter();
        lenders.map(|(_, found)| found).collect()
    }

    /// Returns a text for each folder of objects that the repository borrows from
    /// and that a tent with the list does not open. It names the folder, and the line that would open it.
    /// The texts tell what lies outside the tent, so they are for the user alone.
    /// They hold the bytes of paths as they are, so they are not safe to print.
    pub fn closed_lenders(&self, list: &List) -> Vec<Vec<u8>> {
        let lenders = self.named_and_found_lenders().into_iter();
        lenders
            .filter(|(_, found)| !list.can_read(found))
            .map(|(named, _)| self.text_of_closed_lender(&named))
            .collect()
    }

    /// Returns a text for each lender that the repository or a lender names and that a tent with the list
    /// cannot read. The texts depend on nothing that the tent cannot read: a lender is named
    /// whether or not it is there, and what it borrows from is not looked at.
    /// They hold the bytes of paths as they are, so they are not safe to print.
    pub fn closed_lenders_seen_in(&self, list: &List) -> Vec<Vec<u8>> {
        let mut closed: Vec<PathBuf> = Vec::new();
        let mut open: Vec<Vec<u8>> = Vec::new();
        let mut borrowing = vec![self.common_folder.join("objects")];
        for _ in 0..LONGEST_CHAIN {
            let mut next = Vec::new();
            for objects in &borrowing {
                let file = objects.join(ALTERNATES);
                let Some(file) = list.reached_by(file.as_os_str().as_bytes()) else {
                    continue;
                };
                for lender in named_lenders(objects, as_path(&file)) {
                    match list.reached_by(lender.as_os_str().as_bytes()) {
                        Some(reached) if !open.contains(&reached) => {
                            next.push(as_path(&reached).to_path_buf());
                            open.push(reached);
                        }
                        Some(_) => {}
                        None => {
                            let named = name_without_parent_steps(&lender, |path| {
                                list.followed_in_tent(path)
                            });
                            if !closed.contains(&named) {
                                closed.push(named);
                            }
                        }
                    }
                }
            }
            borrowing = next;
        }
        let closed = closed.iter();
        closed
            .map(|named| self.text_of_closed_lender(named))
            .collect()
    }

    /// Returns each lender that is there, with a path without `..` that names it.
    fn named_and_found_lenders(&self) -> Vec<(PathBuf, Found)> {
        let mut lenders: Vec<(PathBuf, Found)> = Vec::new();
        let mut borrowing = vec![self.common_folder.join("objects")];
        for _ in 0..LONGEST_CHAIN {
            let named: Vec<PathBuf> = borrowing
                .iter()
                .flat_map(|one| named_lenders(one, &one.join(ALTERNATES)))
                .collect();
            borrowing.clear();
            for lender in named {
                let Ok(found) = look_up(&lender) else {
                    continue;
                };
                if found.exists && lenders.iter().all(|(_, known)| known.path != found.path) {
                    borrowing.push(PathBuf::from(OsStr::from_bytes(&found.path)));
                    let named = name_without_parent_steps(&lender, |path| {
                        let there = look_up(as_path(path)).ok()?;
                        there.exists.then_some(there.path)
                    });
                    lenders.push((named, found));
                }
            }
        }
        lenders
    }

    /// Returns the text that names a lender which a tent does not open, and the line that would open it.
    fn text_of_closed_lender(&self, lender: &Path) -> Vec<u8> {
        let lender = lender.as_os_str().as_bytes();
        [
            b"the repository ".as_slice(),
            self.common_folder.as_os_str().as_bytes(),
            b" borrows objects from ",
            lender,
            b", which this tent does not open, so git may fail there: \
                someone outside can open it with the line read: [\"",
            lender,
            b"\"] in the policy, for the next tent",
        ]
        .concat()
    }
}

/// Returns the path with each `..` taken out as written, when `leads_to` gives the same for that as for the path,
/// and else where the path leads, which a link before a `..` can make another place.
fn name_without_parent_steps(path: &Path, leads_to: impl Fn(&[u8]) -> Option<Vec<u8>>) -> PathBuf {
    let path = path.as_os_str().as_bytes();
    let short = clean(path);
    match leads_to(path) {
        Some(reached) if leads_to(short.as_os_str().as_bytes()).as_ref() != Some(&reached) => {
            as_path(&reached).to_path_buf()
        }
        _ => short,
    }
}

/// Returns the full paths of the folders that the file `alternates` of the folder of objects names as its lenders.
fn named_lenders(objects: &Path, alternates: &Path) -> Vec<PathBuf> {
    let content = read_small_file(alternates).unwrap_or_default();
    content
        .split(|&byte| byte == b'\n')
        .filter(|line| !line.is_empty() && !line.starts_with(b"#"))
        .map(|line| {
            // Git takes a line whose quotes are not right as it stands.
            let path = unquote(line).unwrap_or_else(|| line.to_vec());
            // A relative path begins at the folder that names it, and joining leaves a full one as it is.
            objects.join(OsStr::from_bytes(&path))
        })
        .collect()
}

/// Returns what a text in quotes stands for by the rules of the C language, as git reads them,
/// and nothing when the line does not start with a quote or is not quoted right.
fn unquote(line: &[u8]) -> Option<Vec<u8>> {
    let mut bytes = line.strip_prefix(b"\"")?.iter().copied();
    let octal = |byte: u8| (b'0'..=b'7').contains(&byte).then(|| byte - b'0');
    let mut text = Vec::new();
    loop {
        let byte = match bytes.next()? {
            b'"' => return Some(text),
            b'\\' => match bytes.next()? {
                b'a' => 0x07,
                b'b' => 0x08,
                b'f' => 0x0c,
                b'n' => b'\n',
                b'r' => b'\r',
                b't' => b'\t',
                b'v' => 0x0b,
                quoted @ (b'\\' | b'"') => quoted,
                first @ b'0'..=b'3' => {
                    let second = octal(bytes.next()?)?;
                    let third = octal(bytes.next()?)?;
                    (first - b'0') * 64 + second * 8 + third
                }
                _ => return None,
            },
            byte => byte,
        };
        text.push(byte);
    }
}
