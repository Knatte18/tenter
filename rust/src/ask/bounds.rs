//! Says which lines an agent cannot ask for in a camp: those that open more than an agent should get by asking.

use super::{Line, Opens};
use crate::decide::{Closing, ReadList, is_name_of_tenter, place_of_tenter};
use crate::finished::{Kind, List};
use crate::list::{FullPath, is_covered};
use crate::look_up::{as_path, clean, full_folders, look_up, names};

/// What the finished list of a tent says about the lines that its agent can ask for.
pub struct Bounds {
    /// The home folder outside, as it is written and looked up.
    homes: Vec<Vec<u8>>,
    /// The value of `PATH` outside.
    outside_path: Vec<u8>,
    places: Vec<(FullPath, Kind)>,
    login_files: Vec<FullPath>,
    /// The host and the port of each address with rules.
    ruled_addresses: Vec<(Vec<u8>, u16)>,
    opens_every_address: bool,
    closing: Closing,
}

impl Bounds {
    /// Returns what the finished list says.
    pub fn of(list: &List) -> Self {
        let logins = list.entries.iter().filter_map(|entry| entry.login.as_ref());
        Self {
            homes: both_forms(list.home.as_bytes()).unwrap_or_default(),
            outside_path: list.outside_path.as_bytes().to_vec(),
            places: list
                .places
                .iter()
                .map(|place| (place.path.clone(), place.kind))
                .collect(),
            login_files: logins.map(|login| login.file.clone()).collect(),
            ruled_addresses: list
                .entries
                .iter()
                .map(|entry| (entry.host.as_bytes().to_vec(), entry.port))
                .collect(),
            opens_every_address: list.every_address,
            closing: Closing::default(),
        }
    }

    /// Returns what a policy with its packs says, as they were read.
    /// It knows what they close outside the open folders too. There is nothing when they give no finished list.
    pub fn of_policy(read: ReadList) -> Option<Self> {
        let list = read.list.ok()?;
        Some(Self {
            closing: read.closing,
            ..Self::of(&list)
        })
    }

    /// Refuses a line that an agent cannot ask for. The reason can hold the value of the line as it is,
    /// and names nothing else that lies outside the tent.
    pub fn check(&self, line: &Line) -> Result<(), String> {
        let value = line.value();
        let fault = match &line.opens {
            Opens::Address { host, port } => self.address_fault(host, *port),
            Opens::Program => None,
            Opens::Reading => self.path_fault(value, false),
            Opens::Writing => self.path_fault(value, true),
        };
        fault.map_or(Ok(()), |fault| Err(format!("{value} {fault}")))
    }

    /// Returns why the address cannot be asked for.
    fn address_fault(&self, host: &str, port: u16) -> Option<&'static str> {
        if self.opens_every_address {
            return Some("is open already, since the policy opens every address");
        }
        let mut ruled = self.ruled_addresses.iter();
        ruled
            .any(|(other, at)| other == host.as_bytes() && *at == port)
            .then_some("has rules already, and only someone outside can change them")
    }

    /// Returns why the path cannot be asked for. A path that leads elsewhere through links is judged by both.
    fn path_fault(&self, value: &str, is_writing: bool) -> Option<&'static str> {
        let written = match (value.strip_prefix('~'), self.homes.first()) {
            (Some(rest), Some(home)) => [home, rest.as_bytes()].concat(),
            _ => value.as_bytes().to_vec(),
        };
        // A path refused for its own text is never looked up, so that the answer says nothing of what lies there.
        let text = clean(&written).into_os_string().into_encoded_bytes();
        if let Some(fault) = self.fault_of_text(&[text]) {
            return Some(fault);
        }
        let Some(forms) = both_forms(&written) else {
            return Some("cannot be looked up");
        };
        let find = |is_refused: &dyn Fn(&[u8]) -> bool| forms.iter().any(|path| is_refused(path));
        if let Some(fault) = self.fault_of_text(&forms) {
            return Some(fault);
        }
        let mut logins = self.login_files.iter();
        if logins.any(|file| find(&|path| file.lies_in(path))) {
            return Some("is or holds a login that a pack names");
        }
        if find(&|path| self.closes(path)) {
            return Some("is closed by the policy");
        }
        if is_writing && find(&|path| self.meets_shell_folder(path)) {
            return Some("is, lies in or holds a folder that the shell outside finds programs in");
        }
        None
    }

    /// Returns why one of the full paths cannot be asked for, judged by its text alone.
    fn fault_of_text(&self, paths: &[Vec<u8>]) -> Option<&'static str> {
        let find = |is_refused: &dyn Fn(&[u8]) -> bool| paths.iter().any(|path| is_refused(path));
        if self.homes.is_empty() || find(&|path| self.holds_home(path)) {
            return Some("is or leads to the home folder, or a folder above it");
        }
        if find(&|path| is_covered(path, b"/run")) {
            return Some("is or leads to something in /run");
        }
        if find(&|path| place_of_tenter(path).is_some()) {
            return Some("is or leads to something that tenter makes for every tent");
        }
        if find(&|path| names(path).any(is_name_of_tenter)) {
            return Some("is, lies in or leads to a name that tenter protects");
        }
        None
    }

    /// Reports whether the path is the home folder or one above it.
    fn holds_home(&self, path: &[u8]) -> bool {
        self.homes.iter().any(|home| is_covered(home, path))
    }

    /// Reports whether the path is closed or lies in a closed folder.
    fn closes(&self, path: &[u8]) -> bool {
        let around = self.places.iter().filter(|(place, _)| place.covers(path));
        let nearest = around.max_by_key(|(place, _)| place.as_bytes().len());
        nearest.is_some_and(|(_, kind)| matches!(kind, Kind::ClosedFolder | Kind::ClosedFile))
            || self.closing.closes(path)
    }

    /// Reports whether writing at the path could change what the shell outside finds as a program.
    fn meets_shell_folder(&self, path: &[u8]) -> bool {
        let folders = full_folders(&self.outside_path);
        folders.iter().any(|folder| {
            let folder = folder.as_os_str().as_encoded_bytes();
            // A folder that cannot be looked up is judged by its name alone.
            let forms = both_forms(folder).unwrap_or_else(|| vec![folder.to_vec()]);
            forms
                .iter()
                .any(|folder| is_covered(folder, path) || is_covered(path, folder))
        })
    }
}

/// Returns the full path as it is written, cleaned, and then what it leads to.
/// There is nothing when it cannot be looked up.
fn both_forms(path: &[u8]) -> Option<Vec<Vec<u8>>> {
    if !path.starts_with(b"/") {
        return None;
    }
    let written = clean(path).into_os_string().into_encoded_bytes();
    let found = look_up(as_path(&written)).ok()?;
    Some(vec![written, found.path])
}
