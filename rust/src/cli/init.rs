//! Does `tenter init`, which makes the first policy of a project.

use std::env;
use std::fs::{self, DirBuilder, File};
use std::io::{self, ErrorKind, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt};
use std::path::{Path, PathBuf};

use super::add::shipped_packs;
use super::output::{readable, tell};
use crate::doors::git_door::table::{FIRST_WORDS, words_beside};
use crate::look_up;
use crate::refusal::Refusal;

/// Returns a policy that opens the worktree of each tent for writing, and the rest of the project for reading,
/// but for `.env`.
/// It lists no pack and no command of git, since only the user knows what the project needs, and says how to add them.
fn first_policy() -> String {
    format!(
        "\
# There are more keys, such as commands for programs and network for addresses. This page explains them all:
# https://github.com/Knatte18/tenter/blob/main/docs/design/packs.md
path:    ..
# An agent can change the git worktree that its tent is started in, or outside git the folder it is started in:
write:   [\"${{worktree}}\"]
# It can read the rest of the project:
read:    [.]
exclude: [.env]
# tenter add <pack> puts a pack in this list: {}
packs:   []
# What an agent may change with git, which needs the pack git. tenter add git writes both. The line can also list:
# {}
# git: [{}]
",
        shipped_packs().join(", "),
        words_beside(&FIRST_WORDS).join(", "),
        FIRST_WORDS.join(", ")
    )
}

/// Makes a `_tenter` folder with a policy in the folder given, or in the current one.
pub fn init(folder: Option<&Path>) -> Result<(), Refusal> {
    let given = folder.unwrap_or(Path::new(""));
    let folder = folder.unwrap_or(Path::new("."));
    let failed = |path: &Path| {
        let path = readable(path.as_os_str().as_bytes());
        move |error: io::Error| Refusal::because(&path, error)
    };
    let full = if folder.is_absolute() {
        folder.to_path_buf()
    } else {
        current_folder().map_err(failed(folder))?.join(folder)
    };
    // A .. is taken as written, as tenter up takes it, also after a link.
    let project = look_up::clean(full.as_os_str().as_bytes());
    let tenter_folder = project.join("_tenter");
    match DirBuilder::new().mode(0o755).create(&tenter_folder) {
        Err(error) if error.kind() == ErrorKind::NotFound => return Err(no_folder(&project)),
        Err(error) if error.kind() == ErrorKind::AlreadyExists => {
            let there = readable(tenter_folder.as_os_str().as_bytes());
            return Err(Refusal::new(format!(
                "{there} is already there, and tenter init changes nothing"
            )));
        }
        made => made.map_err(failed(&tenter_folder))?,
    }
    let file = tenter_folder.join("policy.yaml");
    let mut options = File::options();
    let opened = options.write(true).create_new(true).mode(0o644).open(&file);
    if let Err(error) = opened.and_then(|mut opened| opened.write_all(first_policy().as_bytes())) {
        let reason = failed(&file)(error);
        // The next tenter init would otherwise refuse the folder.
        return Err(match fs::remove_dir_all(&tenter_folder) {
            Ok(()) => reason,
            Err(error) => {
                let left = failed(&tenter_folder)(error);
                Refusal::new(format!("{reason}\n{left}"))
            }
        });
    }
    let words: [&[u8]; 4] = [
        b"made ",
        file.as_os_str().as_bytes(),
        b": read it, put in the packs you need, as with tenter add git, and then run ",
        &command_for("tenter up", given),
    ];
    tell(&words.concat());
    Ok(())
}

/// Returns the command as the user can type it for the folder, which is empty when the command needs none.
/// A folder whose name is not safe to print is given in words, as the folder around `that _tenter`,
/// so the text must name the `_tenter` of that folder before.
/// The words are not safe to print.
pub(super) fn command_for(command: &str, folder: &Path) -> Vec<u8> {
    let folder = folder.as_os_str().as_bytes();
    let start: &[u8] = match folder.first() {
        None => return command.into(),
        // A folder that begins with - would be taken as an option.
        Some(b'-') => b"./",
        Some(_) => b"",
    };
    let word = look_up::as_shell_word(&[start, folder].concat());
    // The text is escaped where it is printed, which would make the command name another path.
    if readable(&word).as_bytes() != word {
        return format!("{command} for the folder around that _tenter").into_bytes();
    }
    [command.as_bytes(), b" ", &word].concat()
}

/// Returns the refusal for a folder that does not exist.
pub(super) fn no_folder(folder: &Path) -> Refusal {
    let folder = readable(folder.as_os_str().as_bytes());
    Refusal::new(format!("there is no folder {folder}"))
}

/// Returns the full path of the current folder. It is the one in the variable `PWD`, links included, when that
/// names the current folder.
pub(super) fn current_folder() -> io::Result<PathBuf> {
    let here = fs::metadata(".")?;
    let named = env::var_os("PWD").map(PathBuf::from).filter(|named| {
        named.is_absolute()
            && fs::metadata(named)
                .is_ok_and(|there| (there.dev(), there.ino()) == (here.dev(), here.ino()))
    });
    named.map_or_else(env::current_dir, Ok)
}
