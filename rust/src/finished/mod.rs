//! The finished list of one tent, as the policy gave it: everything that the tent opens, closes and is started with.
//!
//! It has the one form that the file `list` in the tent's folder has, which `docs/design/rust.md` describes.
//! Its look-ups tell what the list says about a path.
//! What a user has settled is read here too, since the list holds the same logins and commands.

mod links_out;
mod network;
mod settled;
mod unread;

use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use serde::de::Error;
use serde::{Deserialize, Deserializer, Serialize};

pub use crate::list::KindWord as Kind;
use crate::list::{
    Bytes, FullPath, Object, SYSTEM_LINKS, Text, Variable, kind_word, nullable, nullable_object,
    objects,
};
use crate::look_up::{Found, find_program, follow, look_up, read_target};
pub(crate) use links_out::PassedFolders;
pub use links_out::{HeldLinks, LinkOut};
pub(crate) use network::Network;
pub(crate) use settled::settled_form;
pub use settled::{Agreement, read_settled};
pub use unread::UnreadForm;
use unread::why_unread;

/// The version of the form that is written.
pub(crate) const VERSION: u64 = 14;

/// The oldest version that is taken too, so that a live tent keeps its network over an update.
/// Each field that it lacks has a value to count in its place.
const OLDEST_VERSION: u64 = 8;

/// What `v1.1.0` and older versions called their form of the list.
const OLD_NAME: &str = "file";

/// The first version of a tent whose git asks the git doorman in the form that the doorman takes.
const FIRST_THAT_CALLS_DOORMAN: u64 = 11;

/// The first version whose list says which commands of git the tent takes.
const FIRST_WITH_GIT_COMMANDS: u64 = 9;

/// The name that git is listed by, among the programs and among the commands that run outside.
pub(crate) const GIT_NAME: &[u8] = b"git";

/// The finished list. A text is empty where a list of an older version of tenter did not have it.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct List {
    #[serde(deserialize_with = "own_version")]
    pub(crate) version: u64,
    /// In any order. No two may have the same path.
    #[serde(deserialize_with = "objects")]
    pub places: Vec<Place>,
    #[serde(deserialize_with = "objects")]
    pub skipped: Vec<Skipped>,
    #[serde(deserialize_with = "objects")]
    pub folders_to_make: Vec<Folder>,
    /// No two have the same path, and none lies where a folder is made.
    #[serde(default, deserialize_with = "objects")]
    pub files_to_make: Vec<FileToMake>,
    #[serde(deserialize_with = "objects")]
    pub repositories: Vec<Repository>,
    /// What the user should look at, each as one line.
    pub warnings: Vec<Text>,
    /// What the user is told that is as it should be, each as one line.
    pub notes: Vec<Text>,
    /// Every variable but `PATH`.
    #[serde(deserialize_with = "objects")]
    pub environment: Vec<Variable>,
    /// The folders of `PATH` in the tent.
    pub search_path: Vec<FullPath>,
    #[serde(deserialize_with = "objects")]
    pub programs: Vec<Program>,
    /// The words of the policy for what the git door takes. They count only in a tent with git.
    #[serde(default)]
    pub git_commands: Vec<Text>,
    /// The commands that the agent can have run outside. No two have the same name.
    #[serde(default, deserialize_with = "objects")]
    pub outside: Vec<OutsideCommand>,
    /// The folder the program starts in. The tent need not open it.
    pub start_folder: FullPath,
    /// The folder that the camp covers.
    pub project_folder: Text,
    /// Each protected name that was found in what the list opens, locked or not.
    pub protected_names: Vec<FullPath>,
    /// Everything that the policy itself opens, and not only a pack.
    /// What lies in such a folder is not named by itself.
    pub policy_folders: Vec<FullPath>,
    /// The folders that a pack opens as caches, and the lock files beside them,
    /// that are not searched for protected names.
    /// One that the policy itself opens is not among them.
    pub caches: Vec<FullPath>,
    /// What another line opens for writing in `caches`, and that is searched though it is no place of its own.
    pub opened_in_caches: Vec<FullPath>,
    /// Each link that led out when the list was made, in the folders that are searched for protected names
    /// and that the list opens for writing.
    #[serde(default, deserialize_with = "objects")]
    pub links_out: Vec<LinkOut>,
    /// The open addresses. No two have the same host and port.
    #[serde(deserialize_with = "objects")]
    pub network: Vec<Address>,
    /// Whether every address on the internet is open, whatever `network` holds.
    pub every_address: bool,
    /// The addresses with rules. No two have the same host and port.
    #[serde(deserialize_with = "objects")]
    pub entries: Vec<Entry>,
    #[serde(deserialize_with = "objects")]
    pub logins: Vec<WrittenLogin>,
    /// What the tent has in place of every real key.
    #[serde(deserialize_with = "nullable")]
    pub false_key: Option<Text>,
    /// The home folder outside.
    pub home: Text,
    /// The value of `PATH` outside.
    pub outside_path: Text,
    /// What the lines open and close when `--write` narrows nothing.
    #[serde(deserialize_with = "objects")]
    pub widest: Vec<Place>,
    /// The most memory that the tent may use. Without it, there is no limit.
    #[serde(default, deserialize_with = "nullable_object")]
    pub memory: Option<MemoryLimit>,
}

/// The most memory that a tent may use.
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct MemoryLimit {
    /// Is above zero.
    pub mebibytes: u64,
    /// The line that sets the limit.
    #[serde(deserialize_with = "nullable_object")]
    pub decider: Option<Position>,
}

impl MemoryLimit {
    /// Returns the limit in bytes.
    pub fn bytes(&self) -> u64 {
        self.mebibytes.saturating_mul(1 << 20)
    }
}

/// Returns the bytes in the largest unit that gives a whole number, as a policy writes a size when that is possible.
pub(crate) fn size_text(bytes: u64) -> String {
    let units = [(30, "G"), (20, "M"), (10, "K")];
    let whole = units
        .iter()
        .find(|(power, _)| bytes.is_multiple_of(1 << power));
    whole.map_or_else(
        || format!("{bytes} bytes"),
        |(power, unit)| format!("{}{unit}", bytes >> power),
    )
}

/// A line of a policy or a pack.
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Position {
    pub file: Text,
    /// Counts from 1, and is 0 when only the file is known.
    pub line: u64,
}

/// A path that differs from what lies around it, and decides for everything below it down to the next place.
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Place {
    pub path: FullPath,
    #[serde(deserialize_with = "kind_word")]
    pub kind: Kind,
    /// The line that decided the kind. A rule of tenter's own has none.
    #[serde(deserialize_with = "nullable_object")]
    pub decider: Option<Position>,
    /// What a link holds.
    #[serde(deserialize_with = "nullable")]
    pub target: Option<Text>,
    /// What a file that is put in holds.
    #[serde(deserialize_with = "nullable")]
    pub content: Option<Bytes>,
}

/// A line, or a name in one, that opens and closes nothing.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Skipped {
    #[serde(deserialize_with = "nullable_object")]
    pub position: Option<Position>,
    /// Whether the line is one of the policy itself, and not of a pack.
    pub in_policy: bool,
    /// The key that the line stands under.
    pub key: Text,
    /// The line as written.
    pub text: Text,
    pub reason: Text,
}

/// A folder that is made before the tent is.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Folder {
    pub path: FullPath,
    /// The line that has the folder made. One that holds the place of a missing protected folder has none.
    #[serde(deserialize_with = "nullable_object")]
    pub decider: Option<Position>,
}

/// A file that is made, empty, before the tent is.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct FileToMake {
    pub path: FullPath,
    /// The line that has the file made.
    #[serde(deserialize_with = "nullable_object")]
    pub decider: Option<Position>,
}

/// A git repository, or a worktree or submodule of one, in the open folders.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Repository {
    /// The top folder of the checked-out files, when there are any.
    #[serde(deserialize_with = "nullable")]
    pub folder: Option<FullPath>,
    /// The git folder of this checkout.
    pub git_folder: FullPath,
    /// The git folder that holds the history.
    pub common_folder: FullPath,
    /// Whether the lines open `folder` for writing, and `--write` is why the list does not.
    pub narrowed_by_write: bool,
}

/// A program that a line lists by name, and that the tent holds.
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Program {
    pub name: Text,
    /// Where the name was found, before any link is followed.
    pub path: FullPath,
}

/// An open network address, which covers the names below it too.
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Address {
    pub host: Text,
    pub port: u16,
    #[serde(deserialize_with = "nullable_object")]
    pub decider: Option<Position>,
}

/// An address with rules, which hold for that address and port alone.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Entry {
    pub host: Text,
    pub port: u16,
    #[serde(deserialize_with = "nullable_object")]
    pub decider: Option<Position>,
    /// The variable that holds the address in the tent. An entry with `trust` has none.
    #[serde(deserialize_with = "nullable")]
    pub variable: Option<Text>,
    /// The port in the tent that leads to this entry alone. An entry with `trust` has none.
    #[serde(deserialize_with = "nullable")]
    pub local_port: Option<u16>,
    /// The variable that holds the path of the certificates.
    #[serde(deserialize_with = "nullable")]
    pub trust: Option<Text>,
    /// The only requests that are let through.
    #[serde(deserialize_with = "objects")]
    pub allow: Vec<Request>,
    #[serde(deserialize_with = "nullable_object")]
    pub login: Option<Login>,
}

/// A kind of request that is let through.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Request {
    pub method: Text,
    /// Begins with a slash. A part of it that is `*` stands for any one part that is not empty.
    pub path: Text,
}

/// Where a real login lies outside the tent, and where it goes in a request.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Login {
    /// The login file, which need not exist.
    pub file: FullPath,
    /// Leads to the key in the file, one name for each level.
    pub key: Vec<Text>,
    /// The header that gets the key.
    pub header: Text,
    #[serde(deserialize_with = "objects")]
    pub adds: Vec<AddedHeader>,
    /// Leads to the end of the key in the file, when that is known.
    #[serde(deserialize_with = "nullable")]
    pub expires: Option<Vec<Text>>,
    /// The command that renews the file, one text for each word.
    #[serde(deserialize_with = "nullable")]
    pub renew: Option<Vec<Text>>,
    /// The variables that `renew` gets beside `HOME` and `PATH`.
    #[serde(deserialize_with = "objects")]
    pub renew_environment: Vec<Variable>,
}

/// A header that gets a text from the login file.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct AddedHeader {
    pub name: Text,
    /// Leads to the text in the file, one name for each level.
    pub field: Vec<Text>,
}

/// An entry with a login as one file writes it, with the variables of that file.
#[derive(Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct WrittenLogin {
    pub file: Text,
    /// The host with its port.
    pub address: Text,
    /// Everything else that the entry says, one text for each part of it.
    pub rules: Vec<Text>,
    /// The lines that the file has under `env`.
    pub environment: Vec<Text>,
}

/// A repository that an agent can push from, and the address that its branch goes to.
#[derive(Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct PushAddress {
    /// The git folder that holds the history, which all worktrees of the repository share.
    pub repository: FullPath,
    /// The address as the settings of the repository have it.
    pub address: Text,
}

/// A command that an agent can have run outside its tent, as one file writes it, with the program it starts.
#[derive(Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct OutsideCommand {
    pub file: Text,
    /// What the agent calls the command by.
    pub name: Text,
    /// The command as it is written, one text for each word. There is at least one.
    pub words: Vec<Text>,
    /// Whether the agent can add arguments, which then come last.
    pub takes_arguments: bool,
    /// Where the program was found, before any link is followed, and nothing when it was not.
    #[serde(deserialize_with = "nullable")]
    pub program: Option<FullPath>,
}

impl OutsideCommand {
    /// Reports whether the command is a doorman for git, in the place of the one that tenter has.
    pub fn is_git_doorman(&self) -> bool {
        self.name.as_bytes() == GIT_NAME
    }

    /// Reports whether the other is written alike in the same file, whatever program each starts.
    pub fn has_line_of(&self, other: &Self) -> bool {
        self.file == other.file
            && self.name == other.name
            && self.words == other.words
            && self.takes_arguments == other.takes_arguments
    }

    /// Returns the words of the command with a space between them.
    pub fn line(&self) -> Vec<u8> {
        let words: Vec<&[u8]> = self.words.iter().map(Text::as_bytes).collect();
        words.join(&b' ')
    }
}

impl List {
    /// Returns the list that the content of its file holds, and otherwise why there is none.
    pub(crate) fn read(content: &[u8]) -> Result<Self, UnreadForm> {
        serde_json::from_slice(content)
            .map(|Object(list)| list)
            .map_err(|_| why_unread(content, OLDEST_VERSION..=VERSION, OLD_NAME))
    }

    /// Returns a list that opens nothing, for a program that starts in the folder.
    pub(crate) fn that_opens_nothing(start_folder: FullPath) -> Self {
        let empty = || Text::new(Vec::new()).expect("an empty text holds no zero byte");
        Self {
            version: VERSION,
            places: Vec::new(),
            skipped: Vec::new(),
            folders_to_make: Vec::new(),
            files_to_make: Vec::new(),
            repositories: Vec::new(),
            warnings: Vec::new(),
            notes: Vec::new(),
            environment: Vec::new(),
            search_path: Vec::new(),
            programs: Vec::new(),
            git_commands: Vec::new(),
            outside: Vec::new(),
            start_folder,
            project_folder: empty(),
            protected_names: Vec::new(),
            policy_folders: Vec::new(),
            caches: Vec::new(),
            opened_in_caches: Vec::new(),
            links_out: Vec::new(),
            network: Vec::new(),
            every_address: false,
            entries: Vec::new(),
            logins: Vec::new(),
            false_key: None,
            home: empty(),
            outside_path: empty(),
            widest: Vec::new(),
            memory: None,
        }
    }

    /// Reports whether git is among the programs of the tent.
    pub fn holds_git(&self) -> bool {
        self.programs
            .iter()
            .any(|program| program.name.as_bytes() == GIT_NAME)
    }

    /// Reports whether a program of the user's own takes the commands of git that go out of the tent.
    pub fn has_own_git_doorman(&self) -> bool {
        self.outside.iter().any(OutsideCommand::is_git_doorman)
    }

    /// Reports whether the tent holds git and asks the git doorman in a form of an older tenter,
    /// which the doorman no longer takes.
    pub fn has_lost_git_doorman(&self) -> bool {
        self.holds_git() && self.version < FIRST_THAT_CALLS_DOORMAN
    }

    /// Reports whether the list is of a version that says which commands of git the tent takes.
    /// In an older one, an empty `git_commands` says nothing about them.
    pub fn knows_git_commands(&self) -> bool {
        self.version >= FIRST_WITH_GIT_COMMANDS
    }

    /// Reports whether the git of the tent has the git doorman do what changes a locked repository.
    pub fn calls_git_doorman(&self) -> bool {
        self.holds_git() && !self.has_lost_git_doorman() && !self.has_own_git_doorman()
    }

    /// Returns the place that decides for the path, when something opens or closes it.
    /// The path must be full and looked up, as in every look-up here.
    pub fn decide(&self, path: &[u8]) -> Option<&Place> {
        nearest(&self.places, path)
    }

    /// Returns the cache that decides for the path. There is none for a path that lies in no cache,
    /// or in something there that another line opens or closes.
    pub fn cache_around(&self, path: &[u8]) -> Option<&FullPath> {
        let length = |path: &FullPath| path.as_bytes().len();
        let around = self.caches.iter().filter(|cache| cache.covers(path));
        let cache = around.max_by_key(|cache| length(cache))?;
        let is_decided_in_it = self
            .decide(path)
            .is_some_and(|place| length(&place.path) > length(cache));
        let mut opened = self.opened_in_caches.iter();
        let is_opened_in_it =
            opened.any(|opened| length(opened) > length(cache) && opened.covers(path));
        (!is_decided_in_it && !is_opened_in_it).then_some(cache)
    }

    /// Returns the place that lets an agent write at the path when `--write` narrows nothing.
    /// The path need not exist.
    pub fn open_for_writing(&self, path: &[u8]) -> Option<&Place> {
        nearest(&self.widest, path).filter(|place| place.kind == Kind::Write)
    }

    /// Reports whether the path lies in a place whose sockets can be used,
    /// with nothing closed and nothing open for writing on the way.
    pub fn opens_sockets(&self, path: &[u8]) -> bool {
        let mut around = self.decide(path);
        while let Some(place) = around {
            match place.kind {
                Kind::Sockets => return true,
                Kind::Write => return false,
                kind if !kind.is_readable() => return false,
                _ => {}
            }
            let above = place.path.as_path().parent().map(Path::as_os_str);
            around = above.and_then(|above| self.decide(above.as_encoded_bytes()));
        }
        false
    }

    /// Reports whether the link at the path is there in the tent. The folder it lies in must be looked up.
    pub fn has_link(&self, path: &[u8]) -> bool {
        self.decide(path).is_some_and(|place| {
            place.kind.is_readable() || place.kind == Kind::Link && place.path.as_bytes() == path
        })
    }

    /// Reports whether the tent can read what was found, by the links that lead to it.
    pub(crate) fn can_read(&self, found: &Found) -> bool {
        self.decide(&found.path)
            .is_some_and(|place| place.kind.is_readable())
            && self.has_links(found)
    }

    /// Returns where the full path leads by the links that the tent has, and by no others,
    /// so that the answer tells nothing about what lies outside it. There is nothing for links that lead in a ring.
    pub(crate) fn followed_in_tent(&self, path: &[u8]) -> Option<Vec<u8>> {
        let link_at = |at: &[u8]| {
            let is_there = self.has_link(at) || SYSTEM_LINKS.contains(&at);
            is_there.then(|| read_target(at)).flatten()
        };
        follow(b"/", path, &link_at, &|_| false)
    }

    /// Returns where the full path leads in the tent, when the tent can read what is there or would be there.
    /// It tells nothing about what lies outside the tent.
    pub(crate) fn reached_by(&self, path: &[u8]) -> Option<Vec<u8>> {
        let reached = self.followed_in_tent(path)?;
        let place = self.decide(&reached)?;
        place.kind.is_readable().then_some(reached)
    }

    /// Reports whether every link that leads to what was found is there in the tent.
    pub(crate) fn has_links(&self, found: &Found) -> bool {
        let mut links = found.links.iter().map(|link| link.path.as_slice());
        links.all(|link| self.has_link(link) || SYSTEM_LINKS.contains(&link))
    }

    /// Returns where the folders of `PATH` have a program with the name that the tent can start,
    /// before any link is followed. The first folder that has one counts.
    pub fn program_in_search_path(&self, name: &[u8]) -> Option<PathBuf> {
        self.search_path.iter().find_map(|folder| {
            let folder = [folder.as_path().to_path_buf()];
            let path = find_program(&folder, OsStr::from_bytes(name))?;
            let found = look_up(&path).ok()?;
            self.can_read(&found).then_some(path)
        })
    }

    /// Returns the program of the tent that the name of the command hides, before any link is followed.
    /// A doorman for git hides none, since the name git alone still starts git.
    pub fn program_hidden_by(&self, command: &OutsideCommand) -> Option<PathBuf> {
        if command.is_git_doorman() {
            return None;
        }
        self.program_in_search_path(command.name.as_bytes())
    }

    /// Reports whether the list opens the port of the host without rules. The host must be in small letters.
    /// An entry for that host and port goes before what this says.
    pub fn opens_address(&self, host: &[u8], port: u16) -> bool {
        self.every_address
            || self.network.iter().any(|open| {
                let above = host.strip_suffix(open.host.as_bytes());
                open.port == port
                    && above.is_some_and(|above| above.is_empty() || above.ends_with(b"."))
            })
    }

    /// Returns the entry for the host, which must be in small letters, and the port.
    pub fn entry_for(&self, host: &[u8], port: u16) -> Option<&Entry> {
        self.entries
            .iter()
            .find(|entry| entry.host.as_bytes() == host && entry.port == port)
    }

    /// Reports whether something that is not closed lies below the folder.
    pub fn has_open_place_below(&self, folder: &[u8]) -> bool {
        self.places.iter().any(|place| {
            !matches!(place.kind, Kind::ClosedFolder | Kind::ClosedFile)
                && place.path.as_bytes() != folder
                && place.path.lies_in(folder)
        })
    }
}

/// Returns the one of the places that decides for the path.
fn nearest<'a>(places: &'a [Place], path: &[u8]) -> Option<&'a Place> {
    let around = places.iter().filter(|place| place.path.covers(path));
    around.max_by_key(|place| place.path.as_bytes().len())
}

/// Reads the version, and refuses any but those that are taken.
fn own_version<'de, D: Deserializer<'de>>(deserializer: D) -> Result<u64, D::Error> {
    let version = u64::deserialize(deserializer)?;
    if !(OLDEST_VERSION..=VERSION).contains(&version) {
        let reason = format!("the finished list has version {version} and not {VERSION}");
        return Err(D::Error::custom(reason));
    }
    Ok(version)
}
