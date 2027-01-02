//! Finds the repositories in the open folders, locks or opens those that `.git` files lead to,
//! and locks those that `.git` links lead to.

use std::collections::HashSet;
use std::mem;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use super::levels::{Decisions, Level, full_path};
use super::lines::{Gathered, Rule};
use super::look_up::{as_path, look_up, parent};
use super::making::{Refused, position_text, refuse_at};
use crate::finished::{Kind, List, Repository};
use crate::list::is_covered;
use crate::repositories::{self, Checkout};

/// The pack that opens the git folder of a repository outside the open folders.
const GIT_PACK: &str = "git";

impl Gathered<'_> {
    /// Fills in the checkouts that each `.git` in the open folders belongs to.
    /// It adds the rules for the repositories of the worktrees among them,
    /// and for the git folders that the other `.git` files and the `.git` links lead to.
    pub fn find_repositories(&mut self) -> Result<(), Refused> {
        let decided = self.decide()?;
        self.search.checkouts.clear();
        self.search.common_folders.clear();
        self.search.checkouts_inside.clear();
        let mut git_folders = Vec::new();
        let mut others = Vec::new();
        for path in self.search.git_paths.clone() {
            let folder = as_path(parent(&path));
            let is_closed = decided
                .nearest(&path)
                .is_some_and(|around| matches!(around.kind, Kind::ClosedFolder | Kind::ClosedFile));
            let checkout = repositories::repository(folder).or_else(|| {
                repositories::worktree(folder)
                    .filter(|worktree| self.use_worktree(worktree, is_closed, &decided))
            });
            // The tent cannot open a closed .git, so the folder is no checkout there.
            match checkout {
                Some(checkout) if !is_closed => {
                    git_folders.push(checkout.git_folder.clone());
                    self.search.checkouts.push(checkout);
                }
                Some(_) => {}
                None => others.push((folder.to_path_buf(), is_closed)),
            }
        }
        for (folder, is_closed) in others {
            match repositories::submodule(&folder, &git_folders) {
                Some(submodule) if !is_closed => self.search.checkouts.push(submodule),
                Some(_) => {}
                None => self.lock_set_apart(&folder, &decided),
            }
        }
        Ok(())
    }

    /// Locks the git folder that a `.git` file or link in `folder` leads to, when it lies in the open folders,
    /// and keeps every line from opening a part of it for writing. A link on the way there may not be replaceable.
    /// A file that a `.git` link leads to is locked too when it lies in the open folders, whatever it holds.
    /// The file or link may be false, so nothing is opened for it.
    /// The user is told of a git folder that was open for writing.
    fn lock_set_apart(&mut self, folder: &Path, decided: &Decisions) {
        self.lock_file_behind_link(folder, decided);
        let Some(apart) = repositories::set_apart(folder) else {
            return;
        };
        // Git follows what stands in the place of such a link, such as a git folder of the agent's own.
        let git_path = folder.join(".git");
        for found in apart.ways.iter().filter_map(|way| look_up(way).ok()) {
            let links = found.links.into_iter();
            let links = links.map(|link| (link.path, bytes(&git_path).to_vec()));
            self.search.links_to_git_folders.extend(links);
        }
        let git_folder = bytes(&apart.git_folder);
        // A checkout that lies in the git folder itself is opened by lines that name it.
        let top = bytes(folder);
        if top != git_folder && is_covered(top, git_folder) {
            let inside = (git_folder.to_vec(), top.to_vec());
            self.search.checkouts_inside.push(inside);
        }
        if !self.lock_open_repository(git_folder, decided) {
            self.add_common_folder(git_folder);
            return;
        }
        let around = decided.nearest(git_folder);
        if around.is_some_and(|around| around.kind == Kind::Write) {
            let note: [&[u8]; 4] = [
                bytes(folder),
                b"/.git leads to the git folder ",
                git_folder,
                b", which is locked: the git door takes no command there",
            ];
            self.search.notes.push(note.concat());
        }
    }

    /// Adds the rule that locks the file a `.git` link in `folder` leads to, when `decided` opens that.
    fn lock_file_behind_link(&mut self, folder: &Path, decided: &Decisions) {
        // Whoever can rewrite that file chooses where git goes.
        let Some(git_file) = repositories::file_behind_link(folder) else {
            return;
        };
        let git_file = bytes(&git_file);
        let around = decided.nearest(git_file);
        if around.is_some_and(|around| around.kind.is_readable() && around.kind != Kind::Locked) {
            self.add_found(git_file.to_vec(), Rule::of_tenter(Level::Locked, false));
        }
    }

    /// Adds the rule that locks the repository with the git folder `common`, when `decided` opens that.
    /// It reports false, and adds nothing, for one that lies outside the open folders or is closed.
    fn lock_open_repository(&mut self, common: &[u8], decided: &Decisions) -> bool {
        let around = decided.nearest(common);
        let Some(around) = around.filter(|around| around.kind.is_readable()) else {
            return false;
        };
        if self.search.outside.contains(common) {
            return false;
        }
        if around.kind != Kind::Locked {
            self.add_found(common.to_vec(), Rule::of_tenter(Level::Locked, false));
        }
        self.add_common_folder(common);
        true
    }

    /// Adds the rules for the repository that the worktree belongs to.
    /// When the worktree's `.git` is closed, no repository outside the open folders is opened for it.
    /// It reports false when `decided` lets an agent make the folder that vouches for the worktree.
    fn use_worktree(&mut self, worktree: &Checkout, is_closed: bool, decided: &Decisions) -> bool {
        let common = bytes(&worktree.common_folder);
        if self.lock_open_repository(common, decided) {
            return true;
        }
        let vouching = decided.nearest(bytes(&worktree.git_folder));
        if vouching.is_some_and(|vouching| vouching.kind == Kind::Write) {
            return false;
        }
        self.add_common_folder(common);
        let packs = &self.input.sources.packs;
        let has_pack = packs.iter().any(|pack| pack.name == GIT_PACK);
        if is_closed
            || self.search.outside.contains(common)
            || decided.nearest(common).is_some()
            || !has_pack
            || self.refused_place(common).is_some()
        {
            return true;
        }
        self.search.outside.insert(common.to_vec());
        self.add_found(common.to_vec(), Rule::of_tenter(Level::Read, false));
        let folder = worktree.folder.as_deref().map_or(&[][..], bytes);
        let note: [&[u8]; 5] = [
            b"the worktree ",
            folder,
            b" belongs to a repository outside the folders the policy opens: the pack git opens ",
            common,
            b" for reading",
        ];
        self.search.notes.push(note.concat());
        // The worktrees of a bare repository can lie in its folder, and no line opens the others.
        for checkout in repositories::checkouts(&worktree.common_folder) {
            let folder = bytes(&checkout);
            let is_open = decided
                .nearest(folder)
                .is_some_and(|around| around.kind.is_readable());
            if is_covered(folder, common) && folder != common && !is_open {
                self.add_found(folder.to_vec(), Rule::of_tenter(Level::Closed, false));
            }
        }
        true
    }

    /// Records that a `.git` file or link leads to the repository with the git folder `common`.
    fn add_common_folder(&mut self, common: &[u8]) {
        if !self
            .search
            .common_folders
            .iter()
            .any(|known| known == common)
        {
            self.search.common_folders.push(common.to_vec());
        }
    }

    /// Keeps every line from opening something for writing in a repository that a `.git` file or link leads to.
    /// A line without a `*` that does so is refused. The worktrees that lie in such a repository are not part of it,
    /// and neither is the folder of a `.git` file or link that lies in it and leads to it.
    pub fn guard_repositories(&mut self) -> Result<(), Refused> {
        for common in self.search.common_folders.clone() {
            let is_in_checkout = |path: &[u8]| {
                let mut checkouts = self.search.checkouts_inside.iter();
                checkouts.any(|(own, top)| *own == common && is_covered(path, top))
            };
            let inside: Vec<Vec<u8>> = self
                .rules
                .keys()
                .filter(|path| is_covered(path, &common))
                .filter(|path| !is_in_checkout(path) && !is_in_worktree(&common, path))
                .cloned()
                .collect();
            for path in inside {
                self.guard_path_in_repository(&common, &path)?;
            }
        }
        Ok(())
    }

    /// Locks, warns about or refuses what the rules for the path open for writing
    /// in the repository with the git folder `common`.
    fn guard_path_in_repository(&mut self, common: &[u8], path: &[u8]) -> Result<(), Refused> {
        let mut warnings = Vec::new();
        let rules = self.rules.get_mut(path).into_iter().flatten();
        for rule in rules.filter(|rule| rule.level.opens_for_writing()) {
            if path == common {
                let opener = position_text(rule.from.position.as_ref());
                let warning: [&[u8]; 4] = [
                    path,
                    b" is a git folder that a .git file or link leads to, so it is locked, though ",
                    &opener,
                    b" opens it for writing",
                ];
                warnings.push(warning.concat());
            } else if !rule.is_starred {
                let reason: [&[u8]; 4] = [
                    path,
                    b" lies in ",
                    common,
                    b", a git folder that a .git file or link leads to, which nothing opens for writing",
                ];
                return Err(refuse_at(&rule.from, reason.concat()));
            } else {
                rule.level = Level::Locked;
            }
        }
        for warning in warnings {
            self.warn(warning);
        }
        Ok(())
    }

    /// Fills in the repositories of the list, sorted by folder, and warns about each that borrows objects
    /// from a place that the list does not open. The places must be in the list already.
    /// `decided` holds what the list opens, and `widest` what it would open when `--write` narrowed nothing.
    pub fn list_repositories(&mut self, list: &mut List, decided: &Decisions, widest: &Decisions) {
        let mut checkouts = mem::take(&mut self.search.checkouts);
        for common in &self.search.common_folders {
            let is_known = checkouts
                .iter()
                .any(|checkout| bytes(&checkout.git_folder) == common);
            let is_open = decided
                .nearest(common)
                .is_some_and(|around| around.kind.is_readable());
            if !is_known && !self.search.outside.contains(common) && is_open {
                let folder = as_path(common).to_path_buf();
                checkouts.push(Checkout {
                    folder: None,
                    git_folder: folder.clone(),
                    common_folder: folder,
                });
            }
        }
        let mut seen = HashSet::new();
        for checkout in &checkouts {
            if seen.insert(&checkout.common_folder) {
                for warning in checkout.closed_lenders(list) {
                    self.warn(warning);
                }
            }
        }
        checkouts.sort_by_cached_key(|checkout| {
            let folder = checkout.folder.as_deref().map_or(&[][..], bytes);
            [folder, b"\0", bytes(&checkout.git_folder)].concat()
        });
        let is_writable = |decisions: &Decisions, folder: &Path| {
            let around = decisions.nearest(bytes(folder));
            around.is_some_and(|around| around.kind == Kind::Write)
        };
        for checkout in checkouts {
            let narrowed_by_write = checkout
                .folder
                .as_deref()
                .is_some_and(|folder| is_writable(widest, folder) && !is_writable(decided, folder));
            list.repositories.push(Repository {
                folder: checkout
                    .folder
                    .as_deref()
                    .map(|folder| full_path(bytes(folder))),
                git_folder: full_path(bytes(&checkout.git_folder)),
                common_folder: full_path(bytes(&checkout.common_folder)),
                narrowed_by_write,
            });
        }
    }
}

/// Reports whether the path lies in a worktree of the repository `common` that itself lies in `common`.
fn is_in_worktree(common: &[u8], path: &[u8]) -> bool {
    // A line can open a part of a worktree whose .git lies in no open folder, so the repository's own
    // records count.
    repositories::checkouts(as_path(common))
        .iter()
        .any(|folder| {
            let top = bytes(folder);
            top != common
                && is_covered(top, common)
                && is_covered(path, top)
                && repositories::worktree(folder)
                    .is_some_and(|worktree| bytes(&worktree.common_folder) == common)
        })
}

/// Returns the bytes of the path.
fn bytes(path: &Path) -> &[u8] {
    path.as_os_str().as_bytes()
}
