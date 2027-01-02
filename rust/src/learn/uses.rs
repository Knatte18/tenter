//! Gathers which paths a program and all that it starts use, and in what way, from the lines about their calls.

use std::collections::{BTreeMap, HashMap};
use std::io::{self, BufRead, BufReader, Read};

use super::trace::{Call, Entry, Outcome, path_of_open, read_call, split_line, text_of};
use crate::look_up::{as_path, clean, join, look_up, names};

/// The most bytes of a line that is read. The longest path is written in far fewer.
const LONGEST_LINE: u64 = 1 << 17;

/// The longest path that the kernel takes.
const LONGEST_PATH: usize = 4096;

/// The most paths that are kept. With the limits on their bytes, no program can fill the memory with what it does.
const MOST_PATHS: usize = 200_000;

/// The most bytes that the kept paths have together.
const MOST_PATH_BYTES: usize = 1 << 26;

/// The most processes that are followed at once.
const MOST_PROCESSES: usize = 1 << 16;

/// The most bytes that the starts of unfinished calls have together.
const MOST_BEGUN_BYTES: usize = 1 << 26;

/// The argument that stands for the current folder of a process begins with it.
const CURRENT_FOLDER: &[u8] = b"AT_FDCWD<";

/// What was done with a path. A later one needs more than those before it.
#[derive(Clone, Copy, Default, PartialEq, Eq, PartialOrd, Ord)]
pub enum Way {
    /// It was asked whether something lies there, or what it is.
    #[default]
    Looked,
    Read,
    Changed,
}

/// How one path was used.
#[derive(Clone, Copy, Default)]
pub struct Use {
    pub way: Way,
    /// Whether it was started as a program.
    pub is_started: bool,
    /// Whether a folder was made there.
    pub is_made_folder: bool,
    /// Whether it was made, moved or removed, which changes the folder around it.
    pub is_replaced: bool,
    /// Whether a call could have made something there, where nothing lay.
    pub can_make: bool,
    /// Whether it could not be used at least once.
    failed: bool,
    /// Whether it could be used at least once.
    worked: bool,
}

impl Use {
    /// Returns the use of a program that is started.
    pub fn as_program() -> Self {
        Self {
            way: Way::Read,
            is_started: true,
            ..Self::default()
        }
    }

    /// Returns the use of a path that the program only asked about, which went as this one did.
    pub fn as_look(self) -> Self {
        Self {
            failed: self.failed,
            worked: self.worked,
            ..Self::default()
        }
    }

    /// Reports whether the program had to do without the path each time.
    pub fn was_lacking(&self) -> bool {
        self.failed && !self.worked
    }

    /// Takes in another use of the same path.
    fn add(&mut self, other: Self) {
        self.way = self.way.max(other.way);
        self.is_started |= other.is_started;
        self.is_made_folder |= other.is_made_folder;
        self.is_replaced |= other.is_replaced;
        self.can_make |= other.can_make;
        self.failed |= other.failed;
        self.worked |= other.worked;
    }
}

/// Every path that was used.
#[derive(Default)]
pub struct Uses {
    /// The paths are full and hold no `.` and no `..`. Links in them are not followed.
    pub paths: BTreeMap<Vec<u8>, Use>,
    /// Whether any call was seen at all.
    pub has_calls: bool,
    /// Whether some of what was seen was left out, since it was more or longer than what is kept.
    pub is_cut_off: bool,
}

/// What a call does with a path in its arguments.
#[derive(Clone, Copy)]
enum Act {
    Look,
    /// The argument with the number says for what it is opened.
    Open(usize),
    Change,
    /// A file is made when nothing lies there.
    Create,
    /// What lies there is moved or removed.
    Remove,
    /// Something is made there, or moved there.
    Put,
    MakeFolder,
    Start,
}

/// A path in the arguments of a call: the number of the folder it starts in, when that has one, its own number,
/// and what is done with it.
type Named = (Option<usize>, usize, Act);

/// Returns the paths in the arguments of the call with the name.
fn named_paths(call: &str) -> &'static [Named] {
    use Act::{Change, Create, Look, MakeFolder, Open, Put, Remove, Start};
    match call {
        "open" => &[(None, 0, Open(1))],
        "openat" | "openat2" => &[(Some(0), 1, Open(2))],
        "execve" => &[(None, 0, Start)],
        "execveat" => &[(Some(0), 1, Start)],
        "mkdir" => &[(None, 0, MakeFolder)],
        "mkdirat" => &[(Some(0), 1, MakeFolder)],
        "creat" => &[(None, 0, Create)],
        "chmod" | "chown" | "lchown" | "truncate" | "utime" | "utimes" | "setxattr"
        | "lsetxattr" | "removexattr" | "lremovexattr" => &[(None, 0, Change)],
        "fchmodat" | "fchmodat2" | "fchownat" | "utimensat" | "futimesat" => {
            &[(Some(0), 1, Change)]
        }
        "unlink" | "rmdir" => &[(None, 0, Remove)],
        "unlinkat" => &[(Some(0), 1, Remove)],
        "mknod" => &[(None, 0, Put)],
        "mknodat" => &[(Some(0), 1, Put)],
        "rename" => &[(None, 0, Remove), (None, 1, Put)],
        "renameat" | "renameat2" => &[(Some(0), 1, Remove), (Some(2), 3, Put)],
        "link" => &[(None, 0, Look), (None, 1, Put)],
        "linkat" => &[(Some(0), 1, Look), (Some(2), 3, Put)],
        "symlink" => &[(None, 1, Put)],
        "symlinkat" => &[(Some(1), 2, Put)],
        "stat" | "lstat" | "access" | "readlink" | "statfs" | "chdir" | "getxattr"
        | "lgetxattr" | "listxattr" | "llistxattr" => &[(None, 0, Look)],
        "newfstatat" | "statx" | "faccessat" | "faccessat2" | "readlinkat" => &[(Some(0), 1, Look)],
        "inotify_add_watch" => &[(None, 1, Look)],
        _ => &[],
    }
}

/// Reports whether the call with the name starts a process that goes on in the same folder.
fn is_fork(call: &str) -> bool {
    matches!(call, "fork" | "vfork" | "clone" | "clone3")
}

/// Follows the processes of a program through the lines about them.
struct Follower {
    start_folder: Vec<u8>,
    /// The current folder of each process, as far as it is known.
    folders: HashMap<u32, Option<Vec<u8>>>,
    /// The start of the call that each process is in.
    begun: HashMap<u32, Vec<u8>>,
    /// The bytes that the starts in `begun` have together.
    begun_bytes: usize,
    uses: Uses,
    /// The bytes that the paths in `uses` have together.
    path_bytes: usize,
}

/// Returns what the lines say, which must be about a program that starts in the folder. It reads them to their end.
pub fn read_uses(lines: impl Read, start_folder: &[u8]) -> io::Result<Uses> {
    let mut follower = Follower {
        start_folder: start_folder.to_vec(),
        folders: HashMap::new(),
        begun: HashMap::new(),
        begun_bytes: 0,
        uses: Uses::default(),
        path_bytes: 0,
    };
    let mut lines = BufReader::with_capacity(1 << 16, lines);
    let mut line = Vec::new();
    // Whether what is read next belongs to a line that is too long, of which nothing counts.
    let mut is_rest = false;
    loop {
        line.clear();
        let mut part = lines.by_ref().take(LONGEST_LINE);
        if part.read_until(b'\n', &mut line)? == 0 {
            return Ok(follower.uses);
        }
        let is_whole = line.ends_with(b"\n");
        if is_whole && !is_rest {
            follower.take(&line);
        }
        is_rest = !is_whole;
    }
}

impl Follower {
    /// Takes in one line. One that is in no known form changes nothing.
    fn take(&mut self, line: &[u8]) {
        let Some((process, entry)) = split_line(line) else {
            return;
        };
        if !self.folders.contains_key(&process) {
            if self.folders.len() >= MOST_PROCESSES {
                self.uses.is_cut_off = true;
                return;
            }
            let folder = self.folder_of_new();
            self.folders.insert(process, folder);
        }
        match entry {
            Entry::Begun(start) => self.keep_begun(process, start),
            Entry::Ended(rest) => {
                if let Some(start) = self.take_begun(process) {
                    self.take_call(process, &[&start, rest].concat());
                }
            }
            Entry::Whole(text) => self.take_call(process, text),
        }
    }

    /// Keeps the start of the call that the process is in.
    fn keep_begun(&mut self, process: u32, start: &[u8]) {
        self.take_begun(process);
        if self.begun_bytes + start.len() > MOST_BEGUN_BYTES {
            self.uses.is_cut_off = true;
            return;
        }
        self.begun_bytes += start.len();
        self.begun.insert(process, start.to_vec());
    }

    /// Returns the start of the call that the process is in, and keeps it no longer.
    fn take_begun(&mut self, process: u32) -> Option<Vec<u8>> {
        let start = self.begun.remove(&process)?;
        self.begun_bytes -= start.len();
        Some(start)
    }

    /// Keeps the current folder of the process. One that is longer than any path counts as unknown.
    fn set_folder(&mut self, process: u32, folder: Option<Vec<u8>>) {
        let folder = folder.filter(|folder| folder.len() <= LONGEST_PATH);
        self.folders.insert(process, folder);
    }

    /// Returns the folder of a process that no line was about before, when it can be told.
    fn folder_of_new(&self) -> Option<Vec<u8>> {
        if self.folders.is_empty() {
            return Some(self.start_folder.clone());
        }
        // Its first line can come before the one that says who started it.
        let forking = self.begun.iter().filter(|(_, start)| {
            let end = start.iter().position(|&byte| byte == b'(');
            end.is_some_and(|end| str::from_utf8(&start[..end]).is_ok_and(is_fork))
        });
        let mut folders = forking.map(|(process, _)| self.folders.get(process).cloned().flatten());
        let first = folders.next()??;
        folders
            .all(|other| other.as_ref() == Some(&first))
            .then_some(first)
    }

    /// Takes in the call that the text holds.
    fn take_call(&mut self, process: u32, text: &[u8]) {
        let Some(call) = read_call(text) else {
            return;
        };
        self.uses.has_calls = true;
        if let Some(current) = call
            .arguments
            .iter()
            .find(|argument| argument.starts_with(CURRENT_FOLDER))
        {
            self.set_folder(process, path_of_open(current));
        }
        let is_from_nowhere = self.is_from_nowhere(process, &call);
        for &named in named_paths(call.name) {
            if let Some(path) = self.path_in(process, &call, named) {
                let mut used = use_in(&call, named.2);
                used.can_make &= !is_from_nowhere;
                self.add(path, used);
            }
        }
        match (call.name, call.outcome) {
            ("exit" | "exit_group", _) => {
                self.folders.remove(&process);
                self.take_begun(process);
            }
            (name, Outcome::Done(Some(child))) if is_fork(name) => {
                let folder = self.folders.get(&process).cloned().flatten();
                self.folders.entry(child).or_insert(folder);
            }
            ("chdir", Outcome::Done(_)) => {
                let path = self.path_in(process, &call, (None, 0, Act::Look));
                let folder = path.map(|path| match look_up(as_path(&path)) {
                    Ok(found) => found.path,
                    Err(_) => path,
                });
                self.set_folder(process, folder);
            }
            ("fchdir", Outcome::Done(_)) => {
                let folder = call.arguments.first().copied().and_then(path_of_open);
                self.set_folder(process, folder);
            }
            _ => {}
        }
    }

    /// Reports whether the call moves or links something that lies nowhere, which fails outside as well.
    fn is_from_nowhere(&self, process: u32, call: &Call) -> bool {
        let takes_another = matches!(
            call.name,
            "rename" | "renameat" | "renameat2" | "link" | "linkat"
        );
        if !takes_another || call.outcome != Outcome::Missing {
            return false;
        }
        let from = named_paths(call.name).first();
        let path = from.and_then(|&from| self.path_in(process, call, from));
        path.is_some_and(|path| {
            // What the program made itself can lie in a folder that only the tent has.
            let was_made = self.uses.paths.get(&path).is_some_and(|used| used.can_make);
            !was_made && look_up(as_path(&path)).is_ok_and(|found| !found.exists)
        })
    }

    /// Returns the full path that the arguments of the call name, and nothing when it cannot be told.
    fn path_in(&self, process: u32, call: &Call, named: Named) -> Option<Vec<u8>> {
        let (folder, number, _) = named;
        let path = text_of(call.arguments.get(number)?)?;
        if path.is_empty() {
            return None;
        }
        let path = if path.starts_with(b"/") {
            path
        } else {
            let folder = match folder {
                Some(number) => path_of_open(call.arguments.get(number)?)?,
                None => self.folders.get(&process)?.clone()?,
            };
            join(&folder, &path)
        };
        if names(&path).any(|name| name == b"..") {
            // After a link, such a name leads elsewhere than it seems to.
            return look_up(as_path(&path)).ok().map(|found| found.path);
        }
        Some(clean(&path).into_os_string().into_encoded_bytes())
    }

    /// Adds one use of the path.
    fn add(&mut self, path: Vec<u8>, added: Use) {
        if !self.uses.paths.contains_key(&path) {
            let is_full = self.uses.paths.len() >= MOST_PATHS
                || self.path_bytes + path.len() > MOST_PATH_BYTES;
            if is_full || path.len() > LONGEST_PATH {
                self.uses.is_cut_off = true;
                return;
            }
            self.path_bytes += path.len();
        }
        self.uses.paths.entry(path).or_default().add(added);
    }
}

/// Returns the use of a path that the call does this with.
fn use_in(call: &Call, act: Act) -> Use {
    let failed = matches!(call.outcome, Outcome::Missing | Outcome::Refused);
    let mut made = Use {
        failed,
        worked: matches!(call.outcome, Outcome::Done(_)),
        ..Use::default()
    };
    match act {
        Act::Look => {}
        Act::Start => {
            made.way = Way::Read;
            made.is_started = true;
        }
        Act::Open(flags) => {
            let flags = call.arguments.get(flags).copied().unwrap_or_default();
            made.way = way_of_flags(flags);
            made.can_make = words_of(flags).any(|word| matches!(word, b"O_CREAT" | b"O_TMPFILE"));
        }
        Act::Change => made.way = Way::Changed,
        Act::Create => {
            made.way = Way::Changed;
            made.can_make = true;
        }
        Act::Remove => {
            made.way = Way::Changed;
            made.is_replaced = true;
        }
        Act::Put | Act::MakeFolder => {
            made.way = Way::Changed;
            made.is_replaced = true;
            made.can_make = true;
            made.is_made_folder = matches!(act, Act::MakeFolder);
        }
    }
    // Such as making a folder that is there already, which changes nothing.
    if call.outcome == Outcome::Other && made.way == Way::Changed {
        return Use::default();
    }
    made
}

/// Returns the words that the flags of a call consist of.
fn words_of(flags: &[u8]) -> impl Iterator<Item = &[u8]> {
    flags.split(|&byte| !(byte.is_ascii_alphanumeric() || byte == b'_'))
}

/// Returns what a file is opened for, by the words that the call got.
fn way_of_flags(flags: &[u8]) -> Way {
    if words_of(flags).any(|word| word == b"O_PATH") {
        return Way::Looked;
    }
    let is_change = |word: &[u8]| {
        matches!(
            word,
            b"O_WRONLY" | b"O_RDWR" | b"O_CREAT" | b"O_TRUNC" | b"O_TMPFILE"
        )
    };
    if words_of(flags).any(is_change) {
        Way::Changed
    } else {
        Way::Read
    }
}
