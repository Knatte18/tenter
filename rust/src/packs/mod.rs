//! Holds the packs that are shipped with tenter, and brings the copies of them in a project up to date.
//!
//! A copy that nobody has changed is replaced by a newer version, and any other is kept.
//! A pack is a file, and often a folder of the same name beside it. The two count as one.

mod asked;
mod files;
mod moving;
mod shipped;

use std::io;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use crate::look_up::explain;

pub(crate) use asked::{WORD, answer};

/// The pack that is always in, without being listed.
pub(crate) const DEFAULT_PACK: &str = "default";

/// The packs that one version of tenter ships.
pub struct Collection(pub Vec<Pack>);

/// A shipped pack.
pub struct Pack {
    pub name: &'static str,
    /// The content of the pack's file.
    pub file: &'static [u8],
    /// The path, seen from the pack's folder, and the content of each file in it.
    pub folder: &'static [(&'static str, &'static [u8])],
    /// The checksum of every version ever shipped, oldest first. The last one is that of this pack.
    pub checksums: Vec<&'static str>,
}

/// Where the packs of a project lie. Both must lie on the same disk.
pub struct Folders {
    /// Holds the copies that are in use. It is made when it is missing, and the folder around it must exist.
    pub packs: PathBuf,
    /// Holds what tenter writes for itself. It must exist, and be no link.
    pub records: PathBuf,
}

impl Folders {
    /// Returns the folder among the records that holds the shipped version of each pack that was kept.
    fn own_copies(&self) -> PathBuf {
        self.records.join("packs")
    }

    /// Returns the path that the file of the pack with the name has among the copies in use.
    pub(crate) fn copy_of(&self, name: &str) -> PathBuf {
        self.packs.join(files::name_of_file(name))
    }

    /// Returns the path of the file of a kept pack as this tenter ships it.
    pub(crate) fn shipped_copy_of(&self, name: &str) -> PathBuf {
        self.own_copies().join(files::name_of_file(name))
    }
}

/// Which copies are brought up to date.
#[derive(Clone, Copy)]
pub enum Scope {
    /// Only those that are missing. One that is there stays as it is, whatever it holds.
    Missing,
    /// Those that are missing, and those of an earlier version.
    Old,
}

/// What was done with each pack. One that was up to date is in none of the lists.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Updated {
    pub copied: Vec<&'static str>,
    pub replaced: Vec<&'static str>,
    /// Those whose copy is none that was ever shipped.
    pub kept: Vec<&'static str>,
}

/// Why the packs could not all be brought up to date.
/// The reason can hold any byte that a path holds, so it is not safe to print as it is.
#[derive(Debug)]
pub struct Failure {
    pub reason: Vec<u8>,
}

impl Failure {
    /// Returns a failure whose reason is the parts put together.
    fn new(reason: &[&[u8]]) -> Self {
        let reason = reason.concat();
        Self { reason }
    }

    /// Returns what makes a failure of an error about the path.
    fn at(path: &Path) -> impl Fn(io::Error) -> Self {
        move |error| Self::new(&[&explain(&error, bytes_of(path))])
    }

    /// Returns the failure with what was being done with the pack before its reason.
    fn during(self, what: &str, name: &str) -> Self {
        Self::new(&[format!("{what} the pack {name}: ").as_bytes(), &self.reason])
    }
}

impl Collection {
    /// Finishes a move that was cut off, and then brings the copies of the named packs up to date.
    /// It passes over a name that no shipped pack has, and adds what it does to `done`, also when it fails later.
    /// A changed copy is kept, and the shipped version is put in the folder `packs` among the records.
    /// The caller must be the only one that uses the folders, and name no pack twice.
    pub fn bring_up_to_date(
        &self,
        names: &[&[u8]],
        scope: Scope,
        folders: &Folders,
        done: &mut Updated,
    ) -> Result<(), Failure> {
        self.finish_move(folders)?;
        for pack in names.iter().filter_map(|name| self.pack(name)) {
            let name = pack.name;
            if !is_copied(name, &folders.packs)? {
                self.place(pack, folders)
                    .map_err(|failure| failure.during("copy", name))?;
                done.copied.push(name);
                continue;
            }
            if let Scope::Missing = scope {
                continue;
            }
            let sum = files::checksum(&folders.packs, &folders.packs, name)?;
            if !pack.was_shipped_as(sum.as_deref()) {
                let own = folders.own_copies();
                files::make_folder(&own)?;
                files::write(pack, &own)?;
                done.kept.push(name);
            } else if sum.as_deref() != pack.checksums.last().copied() {
                self.place(pack, folders)
                    .map_err(|failure| failure.during("replace", name))?;
                done.replaced.push(name);
            }
        }
        Ok(())
    }

    /// Reports whether the copy of the pack in the folder is one that was shipped at some time.
    /// The copy must be there.
    pub(crate) fn is_unchanged(&self, name: &str, packs: &Path) -> Result<bool, Failure> {
        let Some(pack) = self.pack(name.as_bytes()) else {
            return Ok(false);
        };
        Ok(pack.was_shipped_as(files::checksum(packs, packs, name)?.as_deref()))
    }

    /// Returns the pack with the name.
    fn pack(&self, name: &[u8]) -> Option<&Pack> {
        self.0.iter().find(|pack| pack.name.as_bytes() == name)
    }
}

impl Pack {
    /// Reports whether some version of the pack has the checksum.
    fn was_shipped_as(&self, sum: Option<&str>) -> bool {
        sum.is_some_and(|sum| self.checksums.contains(&sum))
    }
}

/// Reports whether the copying of a pack was cut off, as the folder of records shows.
pub(crate) fn has_move(records: &Path) -> Result<bool, Failure> {
    files::is_there(&records.join(moving::MOVE_NAME))
}

/// Reports whether the folder holds a copy of the pack.
/// A folder of the pack without its file is refused, since a new copy would take the place of what the user has there.
fn is_copied(name: &str, packs: &Path) -> Result<bool, Failure> {
    let file_name = files::name_of_file(name);
    if files::is_there(&packs.join(&file_name))? {
        return Ok(true);
    }
    let folder = packs.join(name);
    if files::is_there(&folder)? {
        let advice =
            format!(" is there without its {file_name}: put the file back, or remove the folder");
        return Err(Failure::new(&[bytes_of(&folder), advice.as_bytes()]));
    }
    Ok(false)
}

/// Returns the bytes of the path.
fn bytes_of(path: &Path) -> &[u8] {
    path.as_os_str().as_bytes()
}
