//! Does `tenter init`, which makes the first policy of a project.

use std::env;
use std::fs::{self, DirBuilder, File};
use std::io::{self, ErrorKind, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt};
use std::path::{Path, PathBuf};

use super::output::{readable, tell};
use crate::look_up;
use crate::refusal::Refusal;

/// Opens the project but for `.env`, and names no pack, since only the user knows which tools it needs.
const FIRST_POLICY: &str = "\
path:    ..
write:   [.]
exclude: [.env]
packs:   []      # none. You can add: claude, dotnet, git, go
";

/// Makes a `_tenter` folder with a policy in the folder given, or in the current one.
pub fn init(folder: Option<&Path>) -> Result<(), Refusal> {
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
    let tenter_folder = look_up::clean(full.as_os_str().as_bytes()).join("_tenter");
    match DirBuilder::new().mode(0o755).create(&tenter_folder) {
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
    if let Err(error) = opened.and_then(|mut opened| opened.write_all(FIRST_POLICY.as_bytes())) {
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
    let words: [&[u8]; 3] = [
        b"made ",
        file.as_os_str().as_bytes(),
        b": read it, and then run tenter up",
    ];
    tell(&words.concat());
    Ok(())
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
