//! Makes a pack of what a program used and an ordinary tent does not open.

use std::collections::{BTreeMap, BTreeSet};
use std::ffi::OsStr;
use std::fs::{self, File};
use std::io::Read;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;

use rustix::fs::{Access, OFlags, access};

use super::gathering::{cache_around, gathered, in_system_folder, is_shared};
use super::login_places::{has_login_place_below, login_place_around};
use super::uses::{Use, Uses, Way};
use crate::ask::{Bounds, Line};
use crate::decide::place_of_tenter;
use crate::finished::Kind;
use crate::list::{SYSTEM_LINKS, is_covered};
use crate::look_up::{
    Found, as_path, find_program, full_folders, is_folder, join, look_up, name_of, names, parent,
};
use crate::policy::written;

/// The folders that each tent has of its own, or that say something about the machine and hold no file of a program.
const OWN_FOLDERS: [&[u8]; 5] = [b"/dev", b"/proc", b"/run", b"/sys", b"/tmp"];

/// The file that marks a folder as one that a program can make again.
const CACHE_MARK: &[u8] = b"CACHEDIR.TAG";

/// The most bytes that the kernel reads of the line that says which program runs a script.
const LONGEST_FIRST_LINE: u64 = 256;

/// The name of the program that a pack of its own opens.
const GIT: &[u8] = b"git";

/// What a program is seen from: the camp that it ran in, and the user who ran it.
pub struct Ground<'a> {
    /// What an ordinary tent of the camp opens and closes.
    pub bounds: &'a Bounds,
    /// The looked-up path of the folder that the camp covers.
    pub project_folder: &'a [u8],
    /// The name of the user, which stands in no proposal.
    pub user: &'a [u8],
}

/// The lines that a program needs beside those of the camp, and what such lines do not say.
#[derive(Default)]
pub struct Proposal {
    commands: BTreeSet<String>,
    read: BTreeSet<String>,
    write: BTreeSet<String>,
    cache: BTreeSet<String>,
    network: BTreeSet<String>,
    /// The places that often hold logins and were used, as they are seen from the home folder.
    pub logins: BTreeSet<&'static str>,
    /// What else was used and has no line, with the reason in words that follow it. It can hold any bytes.
    pub left_out: BTreeMap<Vec<u8>, String>,
    /// Whether git was started, and the camp does not open it.
    pub needs_git: bool,
    /// Whether the program had to do without something that the pack opens, and may use more once it has that.
    pub was_lacking: bool,
}

/// The lists of a pack that paths stand in.
#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
enum List {
    Write,
    Cache,
    Read,
}

/// The paths that a pack is to open, before they are gathered.
#[derive(Default)]
struct Wanted {
    paths: BTreeMap<List, BTreeSet<Vec<u8>>>,
    /// The folders that were only asked about, which count when nothing in them was used.
    asked_about: BTreeSet<Vec<u8>>,
}

impl Proposal {
    /// Returns what the uses and the addresses need on this ground.
    /// An address has its port when that is not 443.
    pub fn of(uses: &Uses, addresses: &BTreeSet<String>, ground: &Ground) -> Self {
        let mut made = Self::default();
        let mut wanted = Wanted::default();
        for (path, used) in with_interpreters(&uses.paths) {
            made.judge(&path, used, uses, ground, &mut wanted);
        }
        made.add_paths(wanted, ground);
        for address in addresses {
            made.add_address(address, ground);
        }
        made
    }

    /// Reports whether the pack would open nothing.
    pub fn is_empty(&self) -> bool {
        self.lists().iter().all(|(_, values)| values.is_empty())
    }

    /// Returns each list of the pack under its key.
    fn lists(&self) -> [(&'static str, &BTreeSet<String>); 5] {
        [
            ("commands", &self.commands),
            ("read", &self.read),
            ("write", &self.write),
            ("cache", &self.cache),
            ("network", &self.network),
        ]
    }

    /// Returns the content of the pack, which is safe to print.
    pub fn pack(&self) -> String {
        let mut text =
            "# What tenter learn saw a program use. Read it before you use it.\n".to_owned();
        for (key, values) in self.lists() {
            if values.is_empty() {
                continue;
            }
            text += &format!("{key}:\n");
            for value in values {
                text += &format!("  - {}\n", written(value));
            }
        }
        text
    }

    /// Decides what one path that was used needs, and adds a path for the pack to `wanted`.
    fn judge(&mut self, path: &[u8], used: Use, uses: &Uses, ground: &Ground, wanted: &mut Wanted) {
        let path = without_system_link(path);
        if ground.is_in_own_folder(&path) {
            return;
        }
        let Ok(found) = look_up(as_path(&path)) else {
            return;
        };
        if let Some(place) = ground.login_place_at(&[&path, &found.path]) {
            if found.exists {
                self.logins.insert(place);
            }
            return;
        }
        let used = if used.is_made_folder && is_folder(&found.path) {
            // Outside, the folder is there already, and making it changes nothing.
            used.as_look()
        } else {
            used
        };
        // What the user cannot change outside either, the program only tried to.
        let is_changed = used.way == Way::Changed && can_change(&found);
        // A call that cannot make what is missing fails outside as well.
        if !found.exists && !(is_changed && used.can_make)
            || found.exists && !is_file_or_folder(&found.path)
        {
            return;
        }
        let open = ground.bounds.opened();
        let is_open = match open.decide(&found.path) {
            Some(place) if is_changed => place.kind == Kind::Write && open.has_links(&found),
            _ => open.can_read(&found),
        };
        if is_open {
            return;
        }
        if !is_changed && let Some(name) = ground.program_at(&path, &found) {
            if name == GIT {
                self.needs_git = true;
            } else if open.program_in_search_path(name).is_none() && self.add_command(name, ground)
            {
                self.was_lacking |= used.was_lacking();
            }
            return;
        }
        let target = if is_changed {
            self.changed_target(&path, &found, used, uses, ground)
        } else {
            self.read_target(&path, &found, used, ground, wanted)
        };
        if let Some((list, target)) = target {
            self.was_lacking |= used.was_lacking();
            wanted.paths.entry(list).or_default().insert(target);
        }
    }

    /// Returns what the pack is to open so that the path can be read.
    fn read_target(
        &mut self,
        path: &[u8],
        found: &Found,
        used: Use,
        ground: &Ground,
        wanted: &mut Wanted,
    ) -> Option<(List, Vec<u8>)> {
        let target = in_system_folder(path);
        let fault = if target == path && !is_folder(&found.path) {
            ground.line(List::Read, target).err()
        } else {
            ground.fault_of_folder(List::Read, target)
        };
        if let Some(reason) = fault {
            // Programs look at the folders around what they use, which says nothing about those.
            if used.way != Way::Looked || !is_folder(&found.path) {
                self.left_out.insert(ground.shown(target), reason);
            }
            return None;
        }
        if used.way == Way::Looked && target == path && is_folder(&found.path) {
            wanted.asked_about.insert(target.to_vec());
            self.was_lacking |= used.was_lacking();
            return None;
        }
        Some((List::Read, target.to_vec()))
    }

    /// Returns what the pack is to open so that the path can be changed.
    fn changed_target(
        &mut self,
        path: &[u8],
        found: &Found,
        used: Use,
        uses: &Uses,
        ground: &Ground,
    ) -> Option<(List, Vec<u8>)> {
        let is_marked = |folder: &[u8]| {
            let mark = join(folder, CACHE_MARK);
            let is_made = uses
                .paths
                .get(&mark)
                .is_some_and(|mark| mark.way == Way::Changed);
            is_made || as_path(&mark).exists()
        };
        if let Some(cache) = cache_around(path, &is_marked)
            && ground.fault_of_folder(List::Cache, cache).is_none()
            && (cache != path || is_folder(&found.path) || used.is_made_folder)
        {
            return Some((List::Cache, cache.to_vec()));
        }
        if used.is_made_folder && is_made_below(uses, path) {
            return None;
        }
        // A line for a missing path has a folder made there, which would stand in the way of a file.
        let ends = (first_missing(path).len()..=path.len())
            .filter(|&end| end == path.len() || path[end] == b'/')
            .filter(|&end| end < path.len() || used.is_made_folder);
        let mut made = ends.map(|end| &path[..end]);
        if !found.exists
            && let Some(folder) =
                made.find(|folder| ground.fault_of_folder(List::Write, folder).is_none())
        {
            return Some((List::Write, folder.to_vec()));
        }
        if (!found.exists || used.is_replaced)
            && ground.fault_of_folder(List::Write, parent(path)).is_none()
        {
            return Some((List::Write, parent(path).to_vec()));
        }
        if !found.exists {
            let reason = "is a new file, and the folder around it is too wide to open for writing";
            self.left_out.insert(ground.shown(path), reason.to_owned());
            return None;
        }
        self.taken(List::Write, path, ground)
    }

    /// Returns the path with its list, or notes why no line can open it.
    fn taken(&mut self, list: List, path: &[u8], ground: &Ground) -> Option<(List, Vec<u8>)> {
        let fault = if as_path(path).is_file() {
            ground.line(list, path).err()
        } else {
            ground.fault_of_folder(list, path)
        };
        match fault {
            None => Some((list, path.to_vec())),
            Some(reason) => {
                self.left_out.insert(ground.shown(path), reason);
                None
            }
        }
    }

    /// Gathers the paths and adds their lines. What a line for writing opens needs none for reading.
    fn add_paths(&mut self, mut wanted: Wanted, ground: &Ground) {
        let is_used_below = |folder: &[u8]| {
            let mut all = wanted.paths.values().flatten();
            all.any(|path| is_covered(path, folder))
        };
        // The longest come first, so that of the folders on one way only the last counts.
        let mut alone: Vec<Vec<u8>> = Vec::new();
        for folder in wanted.asked_about.iter().rev() {
            let has_below = alone.iter().any(|other| is_covered(other, folder));
            if !has_below && !is_used_below(folder) {
                alone.push(folder.clone());
            }
        }
        wanted.paths.entry(List::Read).or_default().extend(alone);

        let mut opened: Vec<Vec<u8>> = Vec::new();
        for (list, paths) in &wanted.paths {
            let accepts = |folder: &[u8]| ground.fault_of_folder(*list, folder).is_none();
            for path in gathered(paths, &accepts) {
                if opened.iter().any(|other| is_covered(&path, other)) {
                    continue;
                }
                match ground.line(*list, &path) {
                    Err(reason) => {
                        self.left_out.insert(ground.shown(&path), reason);
                    }
                    Ok(value) => {
                        self.list_of(*list).insert(value);
                        // A folder that is read can hold one that is changed, and so needs its own line.
                        opened.extend((*list != List::Read).then_some(path));
                    }
                }
            }
        }
    }

    /// Returns the values under the key of the list.
    fn list_of(&mut self, list: List) -> &mut BTreeSet<String> {
        match list {
            List::Write => &mut self.write,
            List::Cache => &mut self.cache,
            List::Read => &mut self.read,
        }
    }

    /// Adds the program with the name, and reports whether a line can hold it.
    fn add_command(&mut self, name: &[u8], ground: &Ground) -> bool {
        match ground.value("commands", name) {
            Ok(line) => self.commands.insert(line.value().to_owned()),
            Err(reason) => {
                self.left_out.insert(name.to_vec(), reason);
                return false;
            }
        };
        true
    }

    /// Adds the address, unless it is empty or open already. One that no line can hold is left out with that reason.
    fn add_address(&mut self, address: &str, ground: &Ground) {
        if address.is_empty() || ground.bounds.opened().every_address {
            return;
        }
        if Line::new("network", address).is_err() {
            let reason = "is no name, and only names can be opened";
            self.left_out
                .insert(address.as_bytes().to_vec(), reason.to_owned());
            return;
        }
        match ground.value("network", address.as_bytes()) {
            Ok(line) if ground.bounds.opened_already(&line).is_some() => {}
            Ok(line) => {
                self.network.insert(line.value().to_owned());
            }
            Err(reason) => {
                self.left_out.insert(address.as_bytes().to_vec(), reason);
            }
        }
    }
}

impl Ground<'_> {
    /// Reports whether each tent has the path of its own, and neither the project nor the home folder lies there.
    fn is_in_own_folder(&self, path: &[u8]) -> bool {
        let is_in_each_tent = OWN_FOLDERS.iter().any(|folder| is_covered(path, folder))
            || place_of_tenter(path).is_some();
        is_in_each_tent && self.in_home(path).is_none() && !is_covered(path, self.project_folder)
    }

    /// Returns the path as it is seen from the home folder, and nothing for one that does not lie there.
    fn in_home(&self, path: &[u8]) -> Option<Vec<u8>> {
        let seen = self.bounds.seen_from_home(path);
        seen.strip_prefix(b"~/").map(<[u8]>::to_vec)
    }

    /// Returns the path as it is shown to the user, with a `~` for the home folder.
    fn shown(&self, path: &[u8]) -> Vec<u8> {
        self.bounds.seen_from_home(path)
    }

    /// Returns the place for logins that one of the paths is or lies in.
    fn login_place_at(&self, paths: &[&[u8]]) -> Option<&'static str> {
        let mut seen = paths.iter().filter_map(|path| self.in_home(path));
        seen.find_map(|path| login_place_around(&path))
    }

    /// Returns the name that starts the program at the path, when `PATH` outside leads to it.
    fn program_at<'a>(&self, path: &'a [u8], found: &Found) -> Option<&'a [u8]> {
        let folders = full_folders(self.bounds.opened().outside_path.as_bytes());
        let name = name_of(path);
        let around = look_up(as_path(parent(path))).ok()?.path;
        let is_in_path = folders
            .iter()
            .any(|folder| look_up(folder).is_ok_and(|folder| folder.path == around));
        if !is_in_path {
            return None;
        }
        let first = look_up(&find_program(&folders, OsStr::from_bytes(name))?).ok()?;
        (first.path == found.path).then_some(name)
    }

    /// Returns why the folder is too wide for a line of the list, or why no line can open it.
    fn fault_of_folder(&self, list: List, folder: &[u8]) -> Option<String> {
        let Ok(found) = look_up(as_path(folder)) else {
            return Some("cannot be looked up".to_owned());
        };
        // A line follows the links on its way, so the folder that it leads to counts too.
        self.fault_of_width(folder)
            .or_else(|| self.fault_of_width(&found.path))
            .or_else(|| self.line(list, folder).err())
    }

    /// Returns why the folder at the path is too wide to be opened.
    fn fault_of_width(&self, folder: &[u8]) -> Option<String> {
        let in_home = self.in_home(folder);
        if is_shared(folder, in_home.as_deref()) {
            return Some("is a folder that many programs share, which is too wide".to_owned());
        }
        if is_covered(self.project_folder, folder) {
            return Some("is or holds the folder of the project".to_owned());
        }
        in_home
            .is_some_and(|path| has_login_place_below(&path))
            .then(|| "is a folder in which logins often lie".to_owned())
    }

    /// Returns the path as a line of the list holds it, or why no line can open it.
    fn line(&self, list: List, path: &[u8]) -> Result<String, String> {
        let key = if list == List::Read { "read" } else { "write" };
        let line = self.value(key, &self.shown(path))?;
        if let Some(reason) = self.bounds.why_held_to_reading(&line) {
            return Err(without_value(&reason, line.value()));
        }
        Ok(line.value().to_owned())
    }

    /// Returns the line with the value under the key, or why a pack cannot have it, in words that follow the value.
    fn value(&self, key: &str, value: &[u8]) -> Result<Line, String> {
        let text = str::from_utf8(value)
            .map_err(|_| "has a name that is no text, which no line can hold".to_owned())?;
        if holds_word(value, self.user) {
            return Err("holds your user name, which no pack is to have".to_owned());
        }
        let line = Line::new(key, text).map_err(|_| {
            "has a name that is too long or holds a sign that no line can".to_owned()
        })?;
        self.bounds
            .check(&line)
            .map_err(|reason| without_value(&reason, text))?;
        Ok(line)
    }
}

/// Reports whether something could have been made in the folder.
fn is_made_below(uses: &Uses, folder: &[u8]) -> bool {
    let inside = [folder, b"/"].concat();
    let later = uses.paths.range(inside.clone()..);
    later
        .take_while(|(path, _)| path.starts_with(&inside))
        .any(|(_, used)| used.can_make)
}

/// Returns the reason without the value that it begins with.
fn without_value(reason: &str, value: &str) -> String {
    let rest = reason.strip_prefix(value).unwrap_or(reason);
    rest.trim_start().to_owned()
}

/// Reports whether the word stands in the text with no letter and no digit right beside it.
fn holds_word(text: &[u8], word: &[u8]) -> bool {
    if word.is_empty() {
        return false;
    }
    let is_part = |byte: Option<&u8>| byte.is_some_and(u8::is_ascii_alphanumeric);
    text.windows(word.len()).enumerate().any(|(at, part)| {
        part == word
            && !is_part(at.checked_sub(1).and_then(|before| text.get(before)))
            && !is_part(text.get(at + word.len()))
    })
}

/// Returns the uses, and with them a start of each program that runs a script which was started.
/// The kernel starts such a program without a call of its own.
fn with_interpreters(uses: &BTreeMap<Vec<u8>, Use>) -> BTreeMap<Vec<u8>, Use> {
    let mut all = uses.clone();
    let started = uses.iter().filter(|(_, used)| used.is_started);
    for (path, _) in started {
        if let Some(interpreter) = interpreter_of(path) {
            all.entry(interpreter).or_insert_with(Use::as_program);
        }
    }
    all
}

/// Returns the program that the first line of the script at the path names, when it has such a line.
fn interpreter_of(path: &[u8]) -> Option<Vec<u8>> {
    // A pipe or a device at the path must neither stop this process nor be read.
    let file = File::options()
        .read(true)
        .custom_flags(OFlags::NONBLOCK.bits().cast_signed())
        .open(as_path(path))
        .ok()?;
    if !file.metadata().ok()?.is_file() {
        return None;
    }
    let mut start = Vec::new();
    file.take(LONGEST_FIRST_LINE).read_to_end(&mut start).ok()?;
    let line = start.strip_prefix(b"#!")?;
    let line = line.split(|&byte| byte == b'\n').next()?.trim_ascii_start();
    let program = line.split(u8::is_ascii_whitespace).next()?;
    let is_clean = names(program).all(|name| !matches!(name, b"." | b".."));
    (program.starts_with(b"/") && is_clean && !program.contains(&0)).then(|| program.to_vec())
}

/// Returns the path through the folder in `/usr` that the system has a link to, when it leads through that link.
fn without_system_link(path: &[u8]) -> Vec<u8> {
    let Some(link) = SYSTEM_LINKS.iter().find(|link| is_covered(path, link)) else {
        return path.to_vec();
    };
    match look_up(as_path(link)) {
        Ok(found) if found.exists => [&found.path, &path[link.len()..]].concat(),
        _ => path.to_vec(),
    }
}

/// Reports whether an ordinary file or a folder lies at the looked-up path.
fn is_file_or_folder(path: &[u8]) -> bool {
    fs::symlink_metadata(as_path(path)).is_ok_and(|about| about.is_file() || about.is_dir())
}

/// Reports whether this user can change what was found, or make it when it is missing.
fn can_change(found: &Found) -> bool {
    let place = if found.exists {
        found.path.as_slice()
    } else {
        parent(first_missing(&found.path))
    };
    access(as_path(place), Access::WRITE_OK).is_ok()
}

/// Returns the first path on the way to the full one, and that one at last, where nothing lies.
fn first_missing(path: &[u8]) -> &[u8] {
    let mut missing = path;
    while parent(missing) != b"/" && !as_path(parent(missing)).exists() {
        missing = parent(missing);
    }
    missing
}
