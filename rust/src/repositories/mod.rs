//! Knows git repositories, worktrees and submodules by the files git keeps for them. It runs no git and changes nothing.
//!
//! An agent may have made every file it reads, so a `.git` file counts only when the git folder it names points back.
//! What cannot be read is not known as anything.

mod files;
mod lenders;

use std::ffi::OsStr;
use std::fs;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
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
    let content = files::read_small_file(file)?;
    let mut path = content.strip_prefix(prefix)?;
    while let [rest @ .., b'\r' | b'\n'] = path {
        path = rest;
    }
    look_up_from(folder_of(file), path)
}

/// Looks up `path`, which starts in `folder` when it is relative, and returns nothing when it leads to nothing.
fn look_up_from(folder: &Path, path: &[u8]) -> Option<PathBuf> {
    if path.is_empty() {
        return None;
    }
    let mut full = Vec::new();
    if !path.starts_with(b"/") {
        full = folder.as_os_str().to_owned().into_vec();
        full.push(b'/');
    }
    full.extend_from_slice(path);
    fs::canonicalize(OsStr::from_bytes(&full)).ok()
}
