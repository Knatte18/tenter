//! Judges the links that git has stored or would make, by where each leads from its place in the checkout.
//! What git has stored counts, since an agent can change a file while git works.

use std::collections::BTreeSet;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use super::changes::Planned;
use super::covers::split_zero;
use super::failure;
use super::rooms::{Room, Unanswered};
use super::settings::Purpose;
use crate::doors::door::waiting::Ends;
use crate::finished::HeldLinks;
use crate::look_up::{as_path, is_folder, join, list_folder, parent, read_target};

/// What git writes for the mode of a symbolic link.
pub(super) const LINK_MODE: &[u8] = b"120000";

/// What the names of the indexes begin and end with that git makes for a commit of some paths alone.
const NEXT_INDEX: [&[u8]; 2] = [b"next-index-", b".lock"];

/// A symbolic link that git has stored.
#[derive(Clone, PartialEq, Eq, PartialOrd, Ord)]
pub(super) struct StoredLink {
    /// The link as seen from the top folder.
    pub file: Vec<u8>,
    /// The name of the object that holds what the link does.
    pub id: Vec<u8>,
}

impl StoredLink {
    /// Returns the link that an entry of the index or of a tree stands for, when it is one.
    /// The object of the entry is the word at `at`, counted from 0.
    pub fn of_entry(entry: &[u8], at: usize) -> Option<Self> {
        let entry = read_entry(entry, at)?;
        (entry.mode == LINK_MODE).then(|| Self {
            file: entry.file.to_vec(),
            id: entry.id.to_vec(),
        })
    }
}

/// A file as the index or a tree has it.
pub(super) struct Entry<'a> {
    pub mode: &'a [u8],
    /// The name of the object that holds its content.
    pub id: &'a [u8],
    /// The file as seen from the top folder.
    pub file: &'a [u8],
}

/// Returns what an entry of the index or of a tree says. The object of the entry is the word at `at`, counted from 0.
pub(super) fn read_entry(entry: &[u8], at: usize) -> Option<Entry<'_>> {
    let end = entry.iter().position(|&byte| byte == b'\t')?;
    let mut words = entry[..end].split(|&byte| byte == b' ');
    Some(Entry {
        mode: words.clone().next()?,
        id: words.nth(at)?,
        file: &entry[end + 1..],
    })
}

/// What a link counts as holding when the repository lacks the object that says it.
/// It leads out of every tent, so that no other link counts as inside by a way through such a one.
const UNREAD_TARGET: &[u8] = b"/proc";

/// What follows the refusal of a command that would make a link which leads out.
const MADE_LINK_ADVICE: &[u8] = b". Someone outside can run the command, \
    or, when the policy can open that place under read, list it there and start a new tent";

/// The path of a link, as seen from the top folder unless it is said to be full, and what it holds.
pub(super) type FileAndTarget = (Vec<u8>, Vec<u8>);

/// The stored links that lead out, and those whose object the repository lacks, which are among the former.
type StoredWaysOut = (Vec<WayOut>, BTreeSet<StoredLink>);

/// A link that leads out of what the asking tent opens.
struct WayOut {
    /// The link as seen from the top folder.
    file: Vec<u8>,
    /// What the link holds.
    target: Vec<u8>,
    /// Where it leads, as far as the tent can see.
    leads_to: Vec<u8>,
}

impl WayOut {
    /// Returns the refusal of a command over the link, which begins with `start`.
    fn refusal(&self, start: &str) -> Vec<u8> {
        [
            start.as_bytes(),
            b" the link ",
            &self.file,
            b", which leads out of this tent to ",
            &self.leads_to,
            b": nothing was changed",
        ]
        .concat()
    }
}

impl Room {
    /// Refuses the git command with the name when a link that it would make leads out from its new place.
    /// A link that is there already and holds the same does not count.
    pub(super) fn refuse_made_links(
        &mut self,
        name: &str,
        planned: &Planned,
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        let (mut links, unread) = self.targets_of(&planned.links, ends)?;
        if let Some(link) = unread.first() {
            return Err(unreadable(link));
        }
        links.extend(planned.disk_links.iter().cloned());
        let mut held = self.holding(&links);
        for file in &planned.not_on_disk {
            held.targets.remove(&self.in_checkout(file));
        }
        let changed = planned.changed.iter().map(|file| self.in_checkout(file));
        held.gone = changed.collect();
        // Git makes a folder of whatever stands above a file that it writes.
        for file in &planned.written {
            let path = self.in_checkout(file);
            let above = as_path(&path).ancestors().skip(1);
            held.gone
                .extend(above.map(|folder| folder.as_os_str().as_bytes().to_vec()));
        }
        links
            .retain(|(file, target)| read_target(&self.in_checkout(file)).as_ref() != Some(target));
        match self.ways_out(links, &held).first() {
            Some(way_out) => {
                let refusal = way_out.refusal(&format!("git {name} would make"));
                Err([refusal.as_slice(), MADE_LINK_ADVICE].concat())
            }
            None => Ok(()),
        }
    }

    /// Returns those of the files that are links in the checkout and hold the same as the stored link in their place.
    /// Each is as seen from the top folder. A stored link that cannot be read is the same as none.
    pub(super) fn unchanged_links(
        &mut self,
        files: &BTreeSet<Vec<u8>>,
        stored: &BTreeSet<StoredLink>,
        ends: &Ends,
    ) -> Result<BTreeSet<Vec<u8>>, Vec<u8>> {
        let stored = stored.iter().filter(|link| files.contains(&link.file));
        let (targets, unread) = self.targets_of(&stored.cloned().collect(), ends)?;
        let unread: BTreeSet<Vec<u8>> = unread.into_iter().map(|link| link.file).collect();
        let unchanged = targets.into_iter().filter(|(file, target)| {
            !unread.contains(file) && read_target(&self.in_checkout(file)).as_ref() == Some(target)
        });
        Ok(unchanged.map(|(file, _)| file).collect())
    }

    /// Refuses the index in the file when a link in it leads out that did not when the command came.
    pub(super) fn refuse_added_links(&mut self, index: &Path, ends: &Ends) -> Result<(), Vec<u8>> {
        let links = self.links_in_index(index, ends)?;
        let now = self.stored_ways_out(&links, ends)?;
        if now.0.is_empty() {
            return Ok(());
        }
        let before = self.links.clone();
        self.refuse_what_is_new("git add would store", now, &before, ends)
    }

    /// Refuses the commit that git is about to make when a link in it leads out that does not in the last commit.
    /// The indexes in `left_over` were there before that git, which therefore commits none of them.
    pub(super) fn refuse_committed_links(
        &mut self,
        left_over: &BTreeSet<PathBuf>,
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        let mut links = BTreeSet::new();
        for index in self.indexes_to_commit(left_over)? {
            links.extend(self.links_in_index(&index, ends)?);
        }
        self.refuse_beyond_head("git commit would store", &links, ends)
    }

    /// Refuses the git command with the name, which makes a commit of the tree,
    /// when a link in that leads out that does not in the last commit.
    pub(super) fn refuse_links_in_tree(
        &mut self,
        name: &str,
        tree: &str,
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        let links = self.links_in_tree(tree, ends)?;
        self.refuse_beyond_head(&format!("git {name} would store"), &links, ends)
    }

    /// Refuses the links when one leads out that does not in the last commit. The refusal begins with `start`.
    fn refuse_beyond_head(
        &mut self,
        start: &str,
        links: &BTreeSet<StoredLink>,
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        let now = self.stored_ways_out(links, ends)?;
        if now.0.is_empty() {
            return Ok(());
        }
        let before = self.links_in_head(ends)?;
        self.refuse_what_is_new(start, now, &before, ends)
    }

    /// Returns the links in the last commit, and none before the first one.
    pub(super) fn links_in_head(
        &mut self,
        ends: &Ends,
    ) -> Result<BTreeSet<StoredLink>, Unanswered> {
        if self.head(ends)?.is_empty() {
            return Ok(BTreeSet::new());
        }
        self.links_in_tree("HEAD", ends)
    }

    /// Refuses when a link leads out that did not among the links `before`,
    /// or one that is not among those cannot be read. The refusal of the former begins with `start`.
    fn refuse_what_is_new(
        &mut self,
        start: &str,
        (now, unread): StoredWaysOut,
        before: &BTreeSet<StoredLink>,
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        if let Some(link) = unread.difference(before).next() {
            return Err(unreadable(link));
        }
        let (mut before, unread_before) = self.stored_ways_out(before, ends)?;
        // A link that takes the place of one that cannot be read is new, whatever it holds.
        before.retain(|way_out| {
            let mut replaced = unread_before.difference(&unread);
            !replaced.any(|link| link.file == way_out.file)
        });
        refuse_new(start, &now, &before)
    }

    /// Returns those of the links that lead out where they and no others are in the checkout.
    fn stored_ways_out(
        &mut self,
        links: &BTreeSet<StoredLink>,
        ends: &Ends,
    ) -> Result<StoredWaysOut, Vec<u8>> {
        let (links, unread) = self.targets_of(links, ends)?;
        let mut held = self.holding(&links);
        held.alone_in = Some(self.top().to_vec());
        Ok((self.ways_out(links, &held), unread))
    }

    /// Returns what has each of the links count as being in its place.
    fn holding(&self, links: &[FileAndTarget]) -> HeldLinks {
        let targets = links
            .iter()
            .map(|(file, target)| (self.in_checkout(file), target.clone()));
        HeldLinks {
            targets: targets.collect(),
            ..HeldLinks::default()
        }
    }

    /// Returns those of the links that lead out, each given with what it holds.
    fn ways_out(&self, links: Vec<FileAndTarget>, held: &HeldLinks) -> Vec<WayOut> {
        let links = links.into_iter();
        links
            .filter_map(|(file, target)| {
                let leads_to = self.way_out(&file, &target, held)?;
                Some(WayOut {
                    file,
                    target,
                    leads_to,
                })
            })
            .collect()
    }

    /// Returns where the link that lies in the checkout now leads, when that is out of what the asking tent opens.
    pub(super) fn way_out_on_disk(&self, file: &[u8]) -> Option<Vec<u8>> {
        let target = read_target(&self.in_checkout(file))?;
        self.way_out(file, &target, &HeldLinks::default())
    }

    /// Returns where the link leads when it holds the target, when that is out of what the asking tent opens.
    /// It tells nothing of the links that the tent cannot see.
    fn way_out(&self, file: &[u8], target: &[u8], held: &HeldLinks) -> Option<Vec<u8>> {
        let path = self.in_checkout(file);
        let folder = parent(&path);
        self.list.way_out(folder, target, held)?;
        let seen = self.list.seen_end(folder, target, held);
        Some(seen.unwrap_or_else(|| target.to_vec()))
    }

    /// Returns each of the links with what it holds, and those whose object the repository lacks,
    /// which come with a target that leads out.
    fn targets_of(
        &mut self,
        links: &BTreeSet<StoredLink>,
        ends: &Ends,
    ) -> Result<(Vec<FileAndTarget>, BTreeSet<StoredLink>), Vec<u8>> {
        let mut unread = BTreeSet::new();
        if links.is_empty() {
            return Ok((Vec::new(), unread));
        }
        let mut question = self.git(Purpose::Question, ["cat-file", "--batch"]);
        for link in links {
            question.input.extend_from_slice(&link.id);
            question.input.push(b'\n');
        }
        let done = self.ask(question, &[], ends)?;
        let mut rest = done.output.as_slice();
        let mut targets = Vec::new();
        for link in links {
            let Some((content, after)) = first_object(rest) else {
                return Err(unreadable(link));
            };
            rest = after;
            let target = match content {
                // Git makes the link with what stands before the first zero byte.
                Some(content) => content.split(|&byte| byte == 0).next().unwrap_or_default(),
                None => {
                    unread.insert(link.clone());
                    UNREAD_TARGET
                }
            };
            targets.push((link.file.clone(), target.to_vec()));
        }
        Ok((targets, unread))
    }

    /// Returns the links in the index in the file.
    fn links_in_index(
        &mut self,
        index: &Path,
        ends: &Ends,
    ) -> Result<BTreeSet<StoredLink>, Vec<u8>> {
        let mut question = self.git(Purpose::Question, ["ls-files", "-z", "--stage"]);
        question.folder = Some(as_path(self.top()).to_path_buf());
        let index = index.as_os_str().as_bytes().to_vec();
        question.environment.push((b"GIT_INDEX_FILE".into(), index));
        let done = self.ask(question, &[], ends)?;
        let entries = split_zero(&done.output).into_iter();
        Ok(entries
            .filter_map(|entry| StoredLink::of_entry(entry, 1))
            .collect())
    }

    /// Returns the links in the commit or tree.
    pub(super) fn links_in_tree(
        &mut self,
        tree: &str,
        ends: &Ends,
    ) -> Result<BTreeSet<StoredLink>, Unanswered> {
        let printed = self.entries_in_tree(tree, ends)?;
        let entries = split_zero(&printed).into_iter();
        Ok(entries
            .filter_map(|entry| StoredLink::of_entry(entry, 2))
            .collect())
    }

    /// Returns the entries of all files in the commit or tree, each of which ends with a zero byte.
    /// The object is the word at 2 in each.
    pub(super) fn entries_in_tree(
        &mut self,
        tree: &str,
        ends: &Ends,
    ) -> Result<Vec<u8>, Unanswered> {
        let words = ["ls-tree", "-r", "-z", "--full-tree", tree];
        let question = self.git(Purpose::Question, words);
        Ok(self.question(question, &[], ends)?.output)
    }

    /// Returns the indexes in the git folder that are made for a commit of some paths alone.
    pub(super) fn next_indexes(&self) -> Result<BTreeSet<PathBuf>, Vec<u8>> {
        let folder = &self.checkout.git_folder;
        let failed = |error| failure("read", folder, error);
        let mut indexes = BTreeSet::new();
        for entry in fs::read_dir(folder).map_err(failed)? {
            let name = entry.map_err(failed)?.file_name();
            let [start, end] = NEXT_INDEX;
            if name.as_bytes().starts_with(start) && name.as_bytes().ends_with(end) {
                indexes.insert(folder.join(name));
            }
        }
        Ok(indexes)
    }

    /// Returns the indexes that a git which waits for its message can make the commit from,
    /// when those in `left_over` were there before it.
    fn indexes_to_commit(&self, left_over: &BTreeSet<PathBuf>) -> Result<Vec<PathBuf>, Vec<u8>> {
        let folder = &self.checkout.git_folder;
        let next = self.next_indexes()?;
        let mut indexes: Vec<PathBuf> = next.difference(left_over).cloned().collect();
        if indexes.is_empty() {
            let lock = folder.join("index.lock");
            let is_locked = fs::symlink_metadata(&lock).is_ok();
            indexes.push(if is_locked {
                lock
            } else {
                folder.join("index")
            });
        }
        Ok(indexes)
    }
}

/// Returns each link on the disk at the full path and below it, with its own full path and what it holds.
/// It follows no link.
pub(super) fn links_on_disk(path: &[u8]) -> Result<Vec<FileAndTarget>, Vec<u8>> {
    let mut links = Vec::new();
    let mut folders = Vec::new();
    match read_target(path) {
        Some(target) => links.push((path.to_vec(), target)),
        None if is_folder(path) => folders.push(path.to_vec()),
        None => {}
    }
    while let Some(folder) = folders.pop() {
        let entries = match list_folder(&folder) {
            Err(error) if error.kind() == ErrorKind::NotFound => continue,
            listed => listed.map_err(|error| failure("read", as_path(&folder), error))?,
        };
        for (name, kind) in entries {
            let path = join(&folder, &name);
            if kind.is_dir() {
                folders.push(path);
            } else if kind.is_symlink()
                && let Some(target) = read_target(&path)
            {
                links.push((path, target));
            }
        }
    }
    Ok(links)
}

/// Returns the refusal of a command over a link whose content git does not give.
fn unreadable(link: &StoredLink) -> Vec<u8> {
    let start: &[u8] = b"git cannot read what the link ";
    [start, &link.file, b" holds: nothing was changed"].concat()
}

/// Refuses the first of the links that lead out now and is not among those that did before.
/// The refusal begins with `start`.
fn refuse_new(start: &str, now: &[WayOut], before: &[WayOut]) -> Result<(), Vec<u8>> {
    let before: BTreeSet<(&[u8], &[u8])> = before
        .iter()
        .map(|one| (one.file.as_slice(), one.target.as_slice()))
        .collect();
    let mut now = now.iter();
    match now.find(|one| !before.contains(&(one.file.as_slice(), one.target.as_slice()))) {
        Some(way_out) => Err(way_out.refusal(start)),
        None => Ok(()),
    }
}

/// Returns the content of the first object in what `git cat-file --batch` printed, and what follows it.
/// An object that git says is missing has no content.
fn first_object(printed: &[u8]) -> Option<(Option<&[u8]>, &[u8])> {
    let end = printed.iter().position(|&byte| byte == b'\n')?;
    let size = printed[..end].rsplit(|&byte| byte == b' ').next()?;
    if size == b"missing" {
        return Some((None, &printed[end + 1..]));
    }
    let size: usize = std::str::from_utf8(size).ok()?.parse().ok()?;
    let (content, rest) = printed[end + 1..].split_at_checked(size)?;
    Some((Some(content), rest.strip_prefix(b"\n")?))
}
