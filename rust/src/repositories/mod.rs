//! Knows git repositories, worktrees and submodules by the files git keeps for them. It runs no git and changes nothing.
//!
//! An agent may have made every file it reads, so a `.git` file counts only when the git folder it names points back.
//! What cannot be read is not known as anything.

mod files;
mod lenders;

use std::ffi::{OsStr, OsString};
use std::fs;
use std::os::unix::ffi::OsStringExt;
use std::path::{Path, PathBuf};

/// The name of the git folder of a repository, and of the file that leads to the one of a worktree or submodule.
const GIT_NAME: &str = ".git";

/// What a `.git` file begins with.
const LINK_PREFIX: &[u8] = b"gitdir: ";

/// A repository, or a worktree or submodule of one. Its paths are looked up.
#[derive(Debug, PartialEq, Eq)]
pub struct Checkout {
    /// The top folder of the checked-out files, when there are any.
    pub folder: Option<PathBuf>,
    /// The git folder of this checkout. For a worktree it lies in `common_folder`.
    pub git_folder: PathBuf,
    /// The git folder that holds the history, and equals `git_folder` but for a worktree.
    pub common_folder: PathBuf,
}

impl Checkout {
    /// Reports whether the repository keeps a record of a worktree by a relative path.
    pub fn has_relative_worktrees(&self) -> bool {
        let records = files::folders_in(&self.common_folder.join("worktrees"));
        records.iter().any(|record| {
            let path = files::read_small_file(&record.join("gitdir"));
            path.is_some_and(|path| !path.starts_with(b"/"))
        })
    }
}

/// Reports whether `path` is a folder that holds a history of its own, whatever it is called.
pub fn is_git_folder(path: &Path) -> bool {
    files::is_file(&path.join("HEAD"))
        && files::is_folder(&path.join("objects"))
        && files::is_folder(&path.join("refs"))
        && !files::exists(&path.join("commondir"))
}

/// Returns the repository whose `.git` is a folder in `folder`, when there is one.
/// The path of `folder` must be looked up.
pub fn repository(folder: &Path) -> Option<Checkout> {
    let git_folder = folder.join(GIT_NAME);
    if !files::is_folder(&git_folder) || !is_git_folder(&git_folder) {
        return None;
    }
    Some(Checkout {
        folder: Some(folder.to_path_buf()),
        common_folder: git_folder.clone(),
        git_folder,
    })
}

/// Returns the worktree whose top folder is `folder`, when it is a real one.
/// The path of `folder` must be looked up.
pub fn worktree(folder: &Path) -> Option<Checkout> {
    let git_file = folder.join(GIT_NAME);
    let git_folder = read_path(&git_file, LINK_PREFIX)?;
    let worktrees = git_folder.parent()?;
    if worktrees.file_name() != Some(OsStr::new("worktrees")) || folder.starts_with(&git_folder) {
        return None;
    }
    let common_folder = worktrees.parent()?.to_path_buf();
    if read_path(&git_folder.join("commondir"), b"")? != common_folder
        || read_path(&git_folder.join("gitdir"), b"")? != git_file
        || !is_git_folder(&common_folder)
    {
        return None;
    }
    Some(Checkout {
        folder: Some(folder.to_path_buf()),
        git_folder,
        common_folder,
    })
}

/// Returns the submodule whose top folder is `folder`, when it is a real one.
/// It must belong to a checkout that has one of `git_folders`, or to a submodule of such a checkout.
/// All the paths must be looked up.
pub fn submodule(folder: &Path, git_folders: &[PathBuf]) -> Option<Checkout> {
    let git_folder = read_path(&folder.join(GIT_NAME), LINK_PREFIX)?;
    let is_in_modules = git_folders.iter().any(|outer| {
        let modules = outer.join("modules");
        git_folder != modules && git_folder.starts_with(&modules)
    });
    if !is_git_folder(&git_folder) || !is_in_modules || configured_folder(&git_folder)? != folder {
        return None;
    }
    Some(Checkout {
        folder: Some(folder.to_path_buf()),
        common_folder: git_folder.clone(),
        git_folder,
    })
}

/// Where a `.git` that is a link, or a file that is not a real worktree's, leads.
#[derive(Debug)]
pub struct SetApart {
    /// The git folder with the history, looked up.
    pub git_folder: PathBuf,
    /// The full paths that are followed to get there, each with the links it goes through.
    /// They are that of the `.git` itself when it is a link, and the one that a file writes.
    pub ways: Vec<PathBuf>,
}

/// Returns the full path that the `.git` file in `folder` writes, with its links and each `..` as written.
/// It returns nothing when there is no such file, and looks up nothing that the path names.
pub fn path_in_git_file(folder: &Path) -> Option<PathBuf> {
    written_path(&folder.join(GIT_NAME), LINK_PREFIX, folder)
}

/// Returns the full path of the `.git` file that the worktree's record in `record` writes,
/// with its links and each `..` as written.
/// It returns nothing when there is no such record, and looks up nothing that the path names.
pub fn path_in_record(record: &Path) -> Option<PathBuf> {
    written_path(&record.join("gitdir"), b"", record)
}

/// Returns where the `.git` file or link in `folder` leads, when that is a history and `folder` is no real worktree.
/// The git folder need not point back, so the file or link may be false. A submodule has such a file too.
/// The path of `folder` must be looked up.
pub fn set_apart(folder: &Path) -> Option<SetApart> {
    let own = folder.join(GIT_NAME);
    if files::is_folder(&own) || worktree(folder).is_some() {
        return None;
    }
    let mut ways = Vec::new();
    let mut named = fs::canonicalize(&own).ok()?;
    if named != own {
        ways.push(own);
    }
    if !files::is_folder(&named) {
        // Git starts a relative path where the link lies, and not where the file does.
        let written = written_path(&named, LINK_PREFIX, folder)?;
        named = fs::canonicalize(&written).ok()?;
        ways.push(written);
    }
    // A worktree that was moved by hand still uses the repository of its old record.
    let git_folder = read_path(&named.join("commondir"), b"").unwrap_or(named);
    has_history(&git_folder).then_some(SetApart { git_folder, ways })
}

/// Returns the file that a `.git` link in `folder` leads to, looked up, whatever the file holds.
/// It returns nothing when `.git` is no link, or leads to no ordinary file.
/// The path of `folder` must be looked up.
pub fn file_behind_link(folder: &Path) -> Option<PathBuf> {
    let own = folder.join(GIT_NAME);
    let named = fs::canonicalize(&own).ok()?;
    (named != own && files::is_file(&named)).then_some(named)
}

/// Reports whether `path` is a git folder with a history of its own,
/// also when `objects` or `refs` there is a link to a folder.
fn has_history(path: &Path) -> bool {
    let leads_to_folder =
        |name: &str| fs::metadata(path.join(name)).is_ok_and(|found| found.is_dir());
    files::is_file(&path.join("HEAD"))
        && leads_to_folder("objects")
        && leads_to_folder("refs")
        && !files::exists(&path.join("commondir"))
}

/// Returns the top folders of the worktrees that the repository with `git_folder` keeps a record of.
/// Those that are gone are left out.
pub fn checkouts(git_folder: &Path) -> Vec<PathBuf> {
    files::folders_in(&git_folder.join("worktrees"))
        .iter()
        .filter_map(|record| read_path(&record.join("gitdir"), b""))
        .map(|git_file| folder_of(&git_file).to_path_buf())
        .collect()
}

/// Returns the top folder of the repository that `folder` lies in, and `folder` itself when it lies in none.
/// In a worktree it is that of the main checkout, or the git folder itself when the repository is bare.
/// The path of `folder` must be looked up.
pub fn top_folder(folder: &Path) -> PathBuf {
    let Some(checkout) = around(folder) else {
        return folder.to_path_buf();
    };
    if checkout.git_folder == checkout.common_folder
        && let Some(top) = checkout.folder
    {
        return top;
    }
    let common = checkout.common_folder;
    if common.file_name() == Some(OsStr::new(GIT_NAME)) {
        return folder_of(&common).to_path_buf();
    }
    configured_folder(&common).unwrap_or(common)
}

/// Returns the innermost checkout that `folder` lies in, or the bare repository, when it lies in one.
/// The path of `folder` must be looked up.
pub fn around(folder: &Path) -> Option<Checkout> {
    if let Some(checkout) = repository(folder).or_else(|| worktree(folder)) {
        return Some(checkout);
    }
    if folder.file_name() != Some(OsStr::new(GIT_NAME)) && is_git_folder(folder) {
        return Some(Checkout {
            folder: None,
            git_folder: folder.to_path_buf(),
            common_folder: folder.to_path_buf(),
        });
    }
    let outer = around(folder.parent()?)?;
    Some(submodule(folder, std::slice::from_ref(&outer.git_folder)).unwrap_or(outer))
}

/// Returns the folder that `path` lies in, and `path` itself for the root.
fn folder_of(path: &Path) -> &Path {
    path.parent().unwrap_or(path)
}

/// Returns the folder that `core.worktree` names in the config of `git_folder`, when one is there.
fn configured_folder(git_folder: &Path) -> Option<PathBuf> {
    let content = files::read_small_file(&git_folder.join("config"))?;
    look_up_from(git_folder, &files::core_worktree(&content)?)
}

/// Returns the looked-up path that `file` holds after `prefix`, when it leads to something.
fn read_path(file: &Path, prefix: &[u8]) -> Option<PathBuf> {
    fs::canonicalize(written_path(file, prefix, folder_of(file))?).ok()
}

/// Returns the full path that `file` holds after `prefix`, with its links as they are written.
/// A relative one starts in `folder`.
fn written_path(file: &Path, prefix: &[u8], folder: &Path) -> Option<PathBuf> {
    let content = files::read_small_file(file)?;
    let mut path = content.strip_prefix(prefix)?;
    while let [rest @ .., b'\r' | b'\n'] = path {
        path = rest;
    }
    full_path_from(folder, path)
}

/// Looks up `path`, which starts in `folder` when it is relative, and returns nothing when it leads to nothing.
fn look_up_from(folder: &Path, path: &[u8]) -> Option<PathBuf> {
    fs::canonicalize(full_path_from(folder, path)?).ok()
}

/// Returns `path` as a full path, which starts in `folder` when it is relative, and nothing for an empty one.
fn full_path_from(folder: &Path, path: &[u8]) -> Option<PathBuf> {
    if path.is_empty() {
        return None;
    }
    let mut full = Vec::new();
    if !path.starts_with(b"/") {
        full = folder.as_os_str().to_owned().into_vec();
        full.push(b'/');
    }
    full.extend_from_slice(path);
    Some(PathBuf::from(OsString::from_vec(full)))
}
