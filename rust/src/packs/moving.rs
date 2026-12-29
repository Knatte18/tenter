//! Puts a pack in place in two moves, first its folder and then its file.
//!
//! What is left to move lies in a folder of its own until both are done, so that a move that was cut off can be finished.

use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use super::files::{
    FILE_ENDING, checksum, is_there, make_folder, make_folders, name_of_file, remove_all, rename,
    write,
};
use super::{Collection, Failure, Folders, Pack, bytes_of};

/// The folder where a pack is made ready.
const READY_NAME: &str = "ready";

/// The folder that holds what is left to move of a pack that is made ready.
pub(super) const MOVE_NAME: &str = "move";

impl Collection {
    /// Puts the pack in place of the copy, or where one is missing. No move may be cut off.
    pub(super) fn place(&self, pack: &Pack, folders: &Folders) -> Result<(), Failure> {
        let ready = folders.records.join(READY_NAME);
        remove_all(&ready)?;
        make_folder(&ready)?;
        write(pack, &ready)?;
        // A pack without a folder gets an empty one here, so that the folder of an earlier version goes away.
        make_folders(&ready.join(pack.name))?;
        rename(&ready, &folders.records.join(MOVE_NAME))?;
        self.finish_move(folders)
    }

    /// Finishes a move that was cut off, and does nothing when there is none.
    /// It refuses to put a pack in place that was never shipped, since an agent could have made it.
    pub(super) fn finish_move(&self, folders: &Folders) -> Result<(), Failure> {
        let unfinished = folders.records.join(MOVE_NAME);
        if !is_there(&unfinished)? {
            return Ok(());
        }
        make_folder(&unfinished)?;
        make_folder(&folders.packs)?;
        for entry in fs::read_dir(&unfinished).map_err(Failure::at(&unfinished))? {
            let name = entry.map_err(Failure::at(&unfinished))?.file_name();
            // The file is moved last, so a pack without one here is in place.
            if let Some(name) = name.as_bytes().strip_suffix(FILE_ENDING.as_bytes()) {
                self.finish_pack(name, &unfinished, &folders.packs)?;
            }
        }
        remove_all(&unfinished)
    }

    /// Moves what is left of the pack with the name to the folder `packs`.
    fn finish_pack(&self, name: &[u8], unfinished: &Path, packs: &Path) -> Result<(), Failure> {
        let unknown = || {
            Failure::new(&[
                b"the move of the pack ",
                name,
                b" cannot be finished: ",
                bytes_of(unfinished),
                b" holds a pack that this tenter does not know: finish with the tenter that began, \
                  or remove that folder and see that the pack in ",
                bytes_of(packs),
                b" is whole",
            ])
        };
        let pack = self.pack(name).ok_or_else(unknown)?;
        let (folder, target) = (unfinished.join(pack.name), packs.join(pack.name));
        let is_folder_left = is_there(&folder)?;
        let folders = if is_folder_left { unfinished } else { packs };
        if !pack.was_shipped_as(checksum(unfinished, folders, pack.name)?.as_deref()) {
            return Err(unknown());
        }
        if is_folder_left {
            remove_all(&target)?;
            rename(&folder, &target)?;
        }
        // An empty folder is that of a pack without one.
        match fs::remove_dir(&target) {
            Err(error)
                if !matches!(
                    error.kind(),
                    ErrorKind::NotFound | ErrorKind::DirectoryNotEmpty
                ) =>
            {
                return Err(Failure::at(&target)(error));
            }
            _ => {}
        }
        let file = name_of_file(pack.name);
        rename(&unfinished.join(&file), &packs.join(&file))
    }
}
