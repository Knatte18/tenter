//! Holds the paths and trees that no line can open or close,
//! and refuses the lines under `write`, `cache` or `lock-files` that lead to a protected name.

use super::levels::{Level, strongest};
use super::lines::{Gathered, RECORDS_NAME, is_always_locked};
use super::look_up::{join, names, parent};
use super::making::Refused;
use crate::list::is_covered;
use crate::policy::is_protected;

/// The places that tenter makes for every tent. A line can still name what lies in the folders.
const REFUSED_PATHS: [&[u8]; 9] = [
    b"/",
    b"/etc",
    b"/run",
    b"/run/user",
    b"/tmp",
    b"/etc/passwd",
    b"/etc/group",
    b"/etc/hosts",
    b"/etc/gitconfig",
];

/// The places that no line can name, nor anything in them.
const REFUSED_TREES: [&[u8]; 4] = [b"/proc", b"/dev", b"/run/tenter", b"/etc/tenter"];

/// Says why no line can name the path, which lies in `refused`.
pub fn refused_reason(path: &[u8], refused: &[u8]) -> Vec<u8> {
    let end = b" which tenter makes for every tent, so no line can name it";
    if path == refused {
        let is = b" is a place that tenter makes for every tent, so no line can name it";
        return [path, is].concat();
    }
    [path, b" lies in ", refused, b",", end].concat()
}

/// Returns the place that tenter makes for every tent, and that the looked-up path is or lies in,
/// when no line can name the path.
pub fn place_of_tenter(path: &[u8]) -> Option<Vec<u8>> {
    if REFUSED_PATHS.contains(&path) {
        return Some(path.to_vec());
    }
    if let Some(tree) = REFUSED_TREES.iter().find(|tree| is_covered(path, tree)) {
        return Some(tree.to_vec());
    }
    let names: Vec<&[u8]> = names(path).collect();
    match names.as_slice() {
        [b"run", b"user", number, rest @ ..] if number.iter().all(u8::is_ascii_digit) => match rest
        {
            [] => Some(path.to_vec()),
            [b"tenter", ..] => Some([b"/run/user/", *number, b"/tenter"].concat()),
            _ => None,
        },
        _ => None,
    }
}

/// Reports whether tenter protects, locks or closes the name in some folder.
pub fn is_name_of_tenter(name: &[u8]) -> bool {
    is_protected(name) || is_always_locked(name) || name == RECORDS_NAME
}

impl Gathered<'_> {
    /// Returns the place of tenter's own that the path is or lies in, when lines cannot name the path.
    pub fn refused_place(&self, path: &[u8]) -> Option<Vec<u8>> {
        if is_covered(path, &self.runtime_folder) {
            return Some(self.runtime_folder.clone());
        }
        place_of_tenter(path)
    }

    /// Refuses a line under `write`, `cache` or `lock-files` that leads into a `.git`, wherever that lies.
    /// It also refuses one that leads to a protected name in a folder the policy opens.
    pub fn check_protected_writes(&self) -> Result<(), Refused> {
        for written in &self.written {
            if names(&written.path).any(|name| name == b".git") {
                let reason = b" lies in a .git, which nothing opens for writing";
                let reason = [written.path.as_slice(), reason].concat();
                return Err(written.line.position.refuse(reason).into());
            }
            let mut folder = b"/".to_vec();
            for name in names(&written.path) {
                if is_protected(name) && !self.is_opened(name) && self.is_opened_by_policy(&folder)
                {
                    let reason: [&[u8]; 4] = [
                        &written.path,
                        b" leads to ",
                        name,
                        b", a name that tenter protects, which only its bare name opens, as in write: [.vscode]",
                    ];
                    return Err(written.line.position.refuse(reason.concat()).into());
                }
                folder = join(&folder, name);
            }
        }
        Ok(())
    }

    /// Reports whether the rules for the path open it, and whether one of the policy's own does,
    /// as `Some(true)`. There is nothing for a path that they do not open.
    pub fn opens(&self, path: &[u8]) -> Option<bool> {
        let rules = self.rules.get(path)?;
        let wins = strongest(rules)?;
        (wins.level != Level::Closed).then(|| rules.iter().any(|rule| rule.from.in_policy))
    }

    /// Reports whether the policy itself opens the path, or a folder around it that nothing closes on the way.
    pub fn is_opened_by_policy(&self, mut path: &[u8]) -> bool {
        loop {
            match self.opens(path) {
                Some(true) => return true,
                None if self.rules.contains_key(path) => return false,
                _ if path == b"/" => return false,
                _ => path = parent(path),
            }
        }
    }
}
