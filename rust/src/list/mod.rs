//! The list that one tent is made from, and the reading of it in the one exact form that this program takes.
//! It holds the finished list, the facts of the start, and the kind of what is made.
//!
//! The form is described in `docs/design/rust.md`.

mod check;
mod files;
mod give;
mod text;

use std::ffi::OsStr;
use std::fmt;
use std::marker::PhantomData;
use std::num::NonZeroU16;
use std::os::unix::ffi::OsStrExt;

use serde::de::value::MapAccessDeserializer;
use serde::de::{IgnoredAny, IntoDeserializer, MapAccess, Visitor};
use serde::{Deserialize, Deserializer, Serialize};

use crate::filter::Made;
use crate::refusal::Refusal;
use crate::{escape, finished};
pub use check::hides_own_place;
pub use files::{
    CERTIFICATES_FILE, GIT_COMMANDS_FILE, HAS_OUTSIDE_COMMANDS_FILE, IGNORE_FILE,
    OWN_GIT_DOORMAN_FILE,
};
pub(crate) use give::{ForProgram, ForRoom, ForTent, GitOfTent, RoomPlaces};

pub use text::{Bytes, FullPath, Text, is_covered};

/// The folder where the kernel shows the groups of processes that it limits together.
/// A process that may write there can move itself out of its group.
pub const GROUPS: &str = "/sys/fs/cgroup";

/// The only version of the form that is taken.
const VERSION: u64 = 5;

/// The paths that are links in every tent when they are links outside, whatever the policy opens.
pub const SYSTEM_LINKS: [&[u8]; 4] = [b"/bin", b"/sbin", b"/lib", b"/lib64"];

/// Everything that one tent is made from.
///
/// Its program and its orders are those that its kind has.
/// No readable place hides what each tent has of its own.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct List {
    #[serde(rename = "version")]
    _version: IgnoredAny,
    #[serde(deserialize_with = "kind_word")]
    pub kind: Made,
    #[serde(deserialize_with = "object")]
    pub finished: Finished,
    /// Empty once the list is read, when these are among the places.
    #[serde(deserialize_with = "objects")]
    moved: Vec<Moved>,
    pub bwrap: FullPath,
    /// The program that gives the tent a group of its own, which a tent has exactly when its memory is limited.
    #[serde(deserialize_with = "nullable")]
    pub systemd_run: Option<FullPath>,
    #[serde(deserialize_with = "object")]
    pub user: User,
    /// What the agent can read about its tent.
    explanation: Bytes,
    /// The certificates of the machine and that of the camp.
    #[serde(deserialize_with = "nullable")]
    certificates: Option<Bytes>,
    /// The file that the git shim is laid over.
    #[serde(deserialize_with = "nullable")]
    pub git: Option<FullPath>,
    /// The settings of git that hold for the whole tent.
    #[serde(deserialize_with = "nullable")]
    git_settings: Option<Bytes>,
    /// The ignore file for git that holds for the whole tent.
    #[serde(deserialize_with = "nullable")]
    git_ignored: Option<Bytes>,
    /// What the tent is made for. A tent without it is made, checked and ended.
    #[serde(deserialize_with = "nullable_object")]
    pub program: Option<Program>,
    /// The folder with the sockets that lead out of the tent.
    #[serde(deserialize_with = "nullable")]
    pub socket_folder: Option<FullPath>,
    /// No two have the same port, and there are none without a socket folder.
    #[serde(deserialize_with = "objects")]
    pub relays: Vec<Relay>,
    /// Where it is written how the tent went.
    #[serde(deserialize_with = "nullable")]
    pub outcome_file: Option<FullPath>,
    /// Where the tent's first process is written before the program starts.
    #[serde(deserialize_with = "nullable")]
    pub first_process_file: Option<FullPath>,
    /// What this program becomes when the tent is gone.
    #[serde(deserialize_with = "nullable_object")]
    pub at_end: Option<Command>,
    /// The number of the open socket that orders come on.
    #[serde(deserialize_with = "nullable")]
    pub orders: Option<u32>,
}

/// What a tent is made from of its finished list.
///
/// The places are sorted by path, part by part between the slashes, and no two have the same.
#[derive(Deserialize)]
#[serde(try_from = "finished::List")]
pub struct Finished {
    pub places: Vec<Place>,
    /// Every variable but `PATH`.
    pub environment: Vec<Variable>,
    pub search_path: Vec<FullPath>,
    git_commands: Vec<Text>,
    /// Whether a program of the user's own takes the commands of git that go out.
    has_own_git_doorman: bool,
    has_outside_commands: bool,
    /// The commands that run outside and that the tent has as programs, which leaves out a doorman for git.
    pub outside_names: Vec<Text>,
    pub start_folder: FullPath,
    /// The most memory that the tent may use, in bytes. Without it, there is no limit.
    pub memory: Option<u64>,
}

/// The user who owns the tent.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct User {
    pub name: Text,
    /// The number that the user has outside.
    pub number: u32,
    /// The number of the user's group outside.
    pub group: u32,
    /// The full path of the home folder, which may lead through links.
    pub home: Text,
}

/// A path that differs from what lies around it, and decides for everything below it down to the next place.
pub struct Place {
    pub path: FullPath,
    pub kind: Kind,
    /// What lies at the path, when that is something else than what lies there outside.
    /// Only a place that can be read or changed has one.
    pub source: Option<FullPath>,
}

/// A file or folder that a room has at another path than its own.
#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Moved {
    /// The path outside.
    pub source: FullPath,
    /// The path in the room.
    pub path: FullPath,
    pub can_be_changed: bool,
}

/// What the tent does with a place.
pub enum Kind {
    /// Can be read.
    Read,
    /// Can be read and changed.
    Write,
    ClosedFolder,
    ClosedFile,
    /// Can be read whatever lies around it, and not changed.
    Locked,
    /// A symbolic link that holds the target, which is never empty.
    Link(Text),
    /// A file with this content, of which the tent has a copy of its own.
    PutIn(Bytes),
    /// An empty folder that can be read, in the place of the real one.
    EmptyFolder,
    /// A folder that can be read, and whose sockets can be used.
    Sockets,
}

impl Kind {
    /// Reports whether what lies in a place of the kind can be read.
    pub(crate) fn is_readable(&self) -> bool {
        match self {
            Self::Read
            | Self::Write
            | Self::Locked
            | Self::PutIn(_)
            | Self::EmptyFolder
            | Self::Sockets => true,
            Self::ClosedFolder | Self::ClosedFile | Self::Link(_) => false,
        }
    }
}

/// An environment variable of the tent. Its name is not empty and holds no `=`.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Variable {
    pub name: Text,
    pub value: Text,
}

impl Variable {
    /// Returns the name and the value.
    pub fn as_pair(&self) -> (&OsStr, &OsStr) {
        let name = OsStr::from_bytes(self.name.as_bytes());
        (name, OsStr::from_bytes(self.value.as_bytes()))
    }
}

/// What a tent is made for.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Program {
    pub name: Text,
    /// Full, or seen from the start folder. Without it, the name is looked up in the search path.
    #[serde(deserialize_with = "nullable")]
    pub path: Option<Text>,
    /// The arguments without the name.
    pub arguments: Vec<Text>,
}

/// A port on the tent's own address, and the socket that its connections are carried to.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Relay {
    pub port: NonZeroU16,
    /// The name of the socket in the socket folder.
    pub socket: Text,
}

/// A program outside the tent.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Command {
    pub path: FullPath,
    /// The arguments without the name.
    pub arguments: Vec<Text>,
}

impl List {
    /// Returns the list that `content` holds, when all of it is right.
    pub fn read(content: &[u8]) -> Result<Self, Refusal> {
        let Versioned { version } = serde_json::from_slice(content).map_err(malformed)?;
        if version != VERSION {
            return Err(Refusal::new(format!(
                "the list has version {version} and not {VERSION}, so another version of tenter wrote it: \
                 run tenter up, and then the command again"
            )));
        }
        let mut list: Self = serde_json::from_slice(content).map_err(malformed)?;
        let moved = std::mem::take(&mut list.moved);
        list.finished.add(moved.into_iter().map(Place::from));
        check::check(&list)?;
        Ok(list)
    }
}

impl Finished {
    /// Adds the places to those that are there.
    fn add(&mut self, places: impl Iterator<Item = Place>) {
        self.places.extend(places);
        // A folder then comes right before all that lies in it.
        self.places
            .sort_by(|one, other| one.path.parts().cmp(other.path.parts()));
    }
}

/// The part of a list that every version of the form has.
#[derive(Deserialize)]
struct Versioned {
    version: u64,
}

/// The word that stands for a kind, which says what the tent does with a place.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum KindWord {
    Read,
    Write,
    ClosedFolder,
    ClosedFile,
    Locked,
    Link,
    PutIn,
    EmptyFolder,
    Sockets,
}

impl KindWord {
    /// Reports whether what lies in a place of the kind can be read.
    pub(crate) fn is_readable(self) -> bool {
        !matches!(self, Self::ClosedFolder | Self::ClosedFile | Self::Link)
    }
}

impl TryFrom<finished::List> for Finished {
    type Error = &'static str;

    fn try_from(list: finished::List) -> Result<Self, Self::Error> {
        let has_own_git_doorman = list.has_own_git_doorman();
        let has_outside_commands = !list.outside.is_empty();
        let by_name = list.outside.into_iter();
        let by_name = by_name.filter(|command| !command.is_git_doorman());
        let places = list.places.into_iter().map(Place::try_from);
        let places = places.collect::<Result<Vec<Place>, _>>()?;
        let mut finished = Self {
            places: Vec::new(),
            environment: list.environment,
            search_path: list.search_path,
            git_commands: list.git_commands,
            has_own_git_doorman,
            has_outside_commands,
            outside_names: by_name.map(|command| command.name).collect(),
            start_folder: list.start_folder,
            memory: list.memory.map(|limit| limit.bytes()),
        };
        finished.add(places.into_iter());
        Ok(finished)
    }
}

impl From<Moved> for Place {
    fn from(moved: Moved) -> Self {
        Self {
            path: moved.path,
            kind: if moved.can_be_changed {
                Kind::Write
            } else {
                Kind::Read
            },
            source: Some(moved.source),
        }
    }
}

impl TryFrom<finished::Place> for Place {
    type Error = &'static str;

    fn try_from(form: finished::Place) -> Result<Self, Self::Error> {
        let kind = match (form.kind, form.target, form.content) {
            (KindWord::Link, Some(target), None) if !target.as_bytes().is_empty() => {
                Kind::Link(target)
            }
            (KindWord::Link, _, _) => return Err("a link must have a target and no content"),
            (KindWord::PutIn, None, Some(content)) => Kind::PutIn(content),
            (KindWord::PutIn, _, _) => return Err("a put-in must have a content and no target"),
            (_, Some(_), _) => return Err("only a link may have a target"),
            (_, _, Some(_)) => return Err("only a put-in may have a content"),
            (KindWord::Read, None, None) => Kind::Read,
            (KindWord::Write, None, None) => Kind::Write,
            (KindWord::ClosedFolder, None, None) => Kind::ClosedFolder,
            (KindWord::ClosedFile, None, None) => Kind::ClosedFile,
            (KindWord::Locked, None, None) => Kind::Locked,
            (KindWord::EmptyFolder, None, None) => Kind::EmptyFolder,
            (KindWord::Sockets, None, None) => Kind::Sockets,
        };
        Ok(Self {
            path: form.path,
            kind,
            source: None,
        })
    }
}

/// Reads a field that may be `null`, but that must be there.
pub(crate) fn nullable<'de, D, T>(deserializer: D) -> Result<Option<T>, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de>,
{
    // Without a function of its own, serde takes a missing field for one that is null.
    Option::deserialize(deserializer)
}

/// A value that is read only from an object, never from an array of its values.
pub(crate) struct Object<T>(pub(crate) T);

impl<'de, T: Deserialize<'de>> Deserialize<'de> for Object<T> {
    fn deserialize<D>(deserializer: D) -> Result<Self, D::Error>
    where
        D: Deserializer<'de>,
    {
        deserializer.deserialize_map(ObjectVisitor(PhantomData))
    }
}

/// Takes the fields of an object, and nothing that is no object.
struct ObjectVisitor<T>(PhantomData<T>);

impl<'de, T: Deserialize<'de>> Visitor<'de> for ObjectVisitor<T> {
    type Value = Object<T>;

    fn expecting(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("an object")
    }

    fn visit_map<A>(self, map: A) -> Result<Self::Value, A::Error>
    where
        A: MapAccess<'de>,
    {
        T::deserialize(MapAccessDeserializer::new(map)).map(Object)
    }
}

/// Reads a field that is an object.
fn object<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de>,
{
    Object::deserialize(deserializer).map(|Object(value)| value)
}

/// Reads an array of objects.
pub(crate) fn objects<'de, D, T>(deserializer: D) -> Result<Vec<T>, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de>,
{
    let objects = Vec::<Object<T>>::deserialize(deserializer)?;
    Ok(objects.into_iter().map(|Object(value)| value).collect())
}

/// Reads a field that is an object or `null`, but that must be there.
pub(crate) fn nullable_object<'de, D, T>(deserializer: D) -> Result<Option<T>, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de>,
{
    let object = Option::<Object<T>>::deserialize(deserializer)?;
    Ok(object.map(|Object(value)| value))
}

/// Reads the word of a kind, which must be a string.
pub(crate) fn kind_word<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de>,
{
    let word = String::deserialize(deserializer)?;
    T::deserialize(word.into_deserializer())
}

/// Returns the refusal of a list that is not in the form.
fn malformed(error: serde_json::Error) -> Refusal {
    // The message can hold a field or a word as the list has it.
    let reason = escape::text(error.to_string().as_bytes());
    Refusal::new(format!("the list has a wrong form: {reason}"))
}
