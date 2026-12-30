//! Reads the policy and the packs in use, and tells which shipped packs have no copy.

use std::fs;
use std::io::ErrorKind;
use std::path::Path;

use super::look_up::{as_path, join};
use crate::camp_path::{POLICY_NAME, Reason, read_ordinary_file};
use crate::list::Text;
use crate::packs::{self, Collection, DEFAULT_PACK};
use crate::policy::{self, LineError, Lines, Name, Policy, Position};

/// The folder in `_tenter` that holds the packs.
const PACKS_NAME: &str = "packs";

/// The policy and the packs in use, as they were read.
pub struct Sources {
    pub policy: Policy,
    /// In the order they count: the default pack first.
    pub packs: Vec<PackInUse>,
    /// The path in the `_tenter` folder and the content of each file that was read.
    pub files: Vec<(Vec<u8>, Vec<u8>)>,
}

/// A pack in use.
pub struct PackInUse {
    pub name: String,
    pub state: State,
    pub lines: Lines,
}

/// How the copy of a pack stands to what tenter has shipped.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum State {
    /// It is some shipped version of the pack.
    AsShipped,
    /// There is none, and the pack is read from the program itself.
    NotCopied,
    /// It is no version that was ever shipped.
    Changed,
}

/// Why the policy and its packs are not read.
pub enum Unread {
    /// The policy or a pack cannot be read.
    Refused(Reason),
    /// Packs must be copied first.
    Unready {
        /// Whether the copying of a pack was cut off, after which nothing more is read.
        is_cut_off: bool,
        /// The names of all shipped packs in use without a copy.
        missing: Vec<String>,
    },
}

impl From<Reason> for Unread {
    fn from(reason: Reason) -> Self {
        Self::Refused(reason)
    }
}

impl From<LineError> for Unread {
    fn from(error: LineError) -> Self {
        Self::Refused(error.into())
    }
}

impl From<packs::Failure> for Unread {
    fn from(failure: packs::Failure) -> Self {
        Self::Refused(Reason::without_line(&[&failure.reason]))
    }
}

/// Returns the policy in the folder with its packs, but for those in `without`. It changes nothing on the disk.
/// With `with_uncopied`, a shipped pack without a copy is read from the program itself,
/// and otherwise it leaves the packs unready.
pub fn read(
    tenter_folder: &Path,
    without: &[Text],
    with_uncopied: bool,
) -> Result<Sources, Unread> {
    if packs::has_move(&tenter_folder.with_file_name(".tenter"))? {
        return Err(Unread::Unready {
            is_cut_off: true,
            missing: Vec::new(),
        });
    }
    let folder = tenter_folder.as_os_str().as_encoded_bytes();
    let file = join(folder, POLICY_NAME);
    let content = read_ordinary_file(&file)?;
    let mut policy = policy::read_policy(&file, &content)?;
    leave_out(&mut policy, &file, without)?;
    let mut sources = Sources {
        files: vec![(POLICY_NAME.to_vec(), content)],
        packs: Vec::new(),
        policy,
    };
    sources.add_packs(folder)?;
    let missing: Vec<String> = sources
        .packs
        .iter()
        .filter(|pack| pack.state == State::NotCopied)
        .map(|pack| pack.name.clone())
        .collect();
    if !with_uncopied && !missing.is_empty() {
        return Err(Unread::Unready {
            is_cut_off: false,
            missing,
        });
    }
    Ok(sources)
}

/// Takes the packs in `without` out of the policy in the file.
/// It refuses one that the policy does not name, and the default pack, which is in every tent.
fn leave_out(policy: &mut Policy, file: &[u8], without: &[Text]) -> Result<(), Reason> {
    let is_named = |pack: &Name, name: &Text| pack.text.as_bytes() == name.as_bytes();
    for name in without {
        let refuse = |reason: &[u8]| {
            let start = b"--without ";
            Reason::without_line(&[start, name.as_bytes(), b" cannot be used: ", reason])
        };
        if name.as_bytes() == DEFAULT_PACK.as_bytes() {
            return Err(refuse(b"that pack is in every tent"));
        }
        if !policy.packs.iter().any(|pack| is_named(pack, name)) {
            return Err(refuse(&[file, b" names no such pack"].concat()));
        }
    }
    policy
        .packs
        .retain(|pack| !without.iter().any(|name| is_named(pack, name)));
    Ok(())
}

impl Sources {
    /// Adds the default pack and those that the policy names, each once.
    fn add_packs(&mut self, tenter_folder: &[u8]) -> Result<(), Unread> {
        let named = self.policy.packs.iter();
        let named: Vec<(String, Option<Position>)> = named
            .map(|name| (name.text.clone(), Some(name.position.clone())))
            .collect();
        for (name, position) in [(DEFAULT_PACK.to_owned(), None)].into_iter().chain(named) {
            if self.packs.iter().all(|pack| pack.name != name) {
                self.add_pack(tenter_folder, name, position.as_ref())?;
            }
        }
        Ok(())
    }

    /// Adds one pack, which the line at `position` names, when a line does.
    fn add_pack(
        &mut self,
        tenter_folder: &[u8],
        name: String,
        position: Option<&Position>,
    ) -> Result<(), Unread> {
        let in_folder = format!("{PACKS_NAME}/{name}.yaml").into_bytes();
        let file = join(tenter_folder, &in_folder);
        let shipped = Collection::shipped();
        // A link that leads nowhere is there all the same, and no copy takes its place.
        let is_missing = fs::symlink_metadata(as_path(&file))
            .is_err_and(|error| error.kind() == ErrorKind::NotFound);
        let (content, state) = if is_missing {
            let Some(pack) = shipped.0.iter().find(|pack| pack.name == name) else {
                let reason = [
                    format!("the pack {name} is not shipped with tenter, and there is no ")
                        .as_bytes(),
                    &file,
                ]
                .concat();
                return Err(match position {
                    Some(position) => position.refuse(reason).into(),
                    None => Reason::without_line(&[&reason]).into(),
                });
            };
            (pack.file.to_vec(), State::NotCopied)
        } else {
            let content = read_ordinary_file(&file)?;
            let packs_folder = join(tenter_folder, PACKS_NAME.as_bytes());
            let state = if shipped.is_unchanged(&name, as_path(&packs_folder))? {
                State::AsShipped
            } else {
                State::Changed
            };
            (content, state)
        };
        let lines = policy::read_pack(&file, &content)?;
        self.files.push((in_folder, content));
        self.packs.push(PackInUse { name, state, lines });
        Ok(())
    }
}
