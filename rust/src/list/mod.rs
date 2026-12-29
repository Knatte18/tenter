//! The finished list of one tent, and the reading of it in the one exact form that this program takes.
//!
//! The form is described in `docs/design/rust.md`.

mod check;
mod text;

use std::ffi::OsStr;
use std::fmt;
use std::marker::PhantomData;
use std::num::NonZeroU16;
use std::os::unix::ffi::OsStrExt;

use serde::de::value::MapAccessDeserializer;
use serde::de::{IgnoredAny, IntoDeserializer, MapAccess, Visitor};
use serde::{Deserialize, Deserializer, Serialize};

use crate::escape;
use crate::refusal::Refusal;
pub use text::{Bytes, FullPath, Text, is_covered};

/// The only version of the form that is taken.
pub const VERSION: u64 = 1;

/// Everything that one tent is made from.
///
/// The places are sorted by path, part by part between the slashes, and no two have the same.
/// No readable one hides what each tent has of its own.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct List {
    #[serde(rename = "version")]
    _version: IgnoredAny,
    pub bwrap: FullPath,
    /// The system call filter in the kernel's own format, which is never empty.
    pub filter: Bytes,
    #[serde(deserialize_with = "objects")]
    pub places: Vec<Place>,
    /// The home folder, which is an empty folder in memory in the tent.
    pub home: FullPath,
    #[serde(deserialize_with = "objects")]
    pub files: Vec<File>,
    /// Every variable but `PATH`.
    #[serde(deserialize_with = "objects")]
    pub environment: Vec<Variable>,
    pub search_path: Vec<FullPath>,
    pub start_folder: FullPath,
    /// What the tent is made for. Without it, the tent takes orders, or is made, checked and ended.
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
    /// The file that the git shim is laid over.
    #[serde(deserialize_with = "nullable")]
    pub git: Option<FullPath>,
    /// Whether the program takes the place of the tent's first one. Its path is then full.
    pub replaces_first: bool,
    /// Whether `/tmp`, `/dev` and the home folder are closed for writing too.
    pub read_only: bool,
    /// The number of the open socket that orders come on. There is then no program.
    #[serde(deserialize_with = "nullable")]
    pub orders: Option<u32>,
    /// The system call filter for the program of each order, which is there exactly when orders are.
    #[serde(deserialize_with = "nullable")]
    pub order_filter: Option<Bytes>,
}

/// A path that differs from what lies around it, and decides for everything below it down to the next place.
#[derive(Deserialize)]
#[serde(try_from = "PlaceForm")]
pub struct Place {
    pub path: FullPath,
    pub kind: Kind,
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

/// A small file that tenter writes in the tent, and that nobody can change there.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct File {
    pub path: FullPath,
    pub content: Bytes,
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
#[derive(Deserialize)]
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
                "the list has version {version} and not {VERSION}, so tenter and tenter-tent are not from one release: \
                 install both from the same one, run tenter up, and start the tent again"
            )));
        }
        let list = serde_json::from_slice(content).map_err(malformed)?;
        check::check(&list)?;
        Ok(list)
    }
}

/// The part of a list that every version of the form has.
#[derive(Deserialize)]
struct Versioned {
    version: u64,
}

/// A place as it is written.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct PlaceForm {
    path: FullPath,
    #[serde(deserialize_with = "kind_word")]
    kind: KindWord,
    #[serde(deserialize_with = "nullable")]
    target: Option<Text>,
    #[serde(deserialize_with = "nullable")]
    content: Option<Bytes>,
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

impl TryFrom<PlaceForm> for Place {
    type Error = &'static str;

    fn try_from(form: PlaceForm) -> Result<Self, Self::Error> {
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
pub(crate) fn kind_word<'de, D>(deserializer: D) -> Result<KindWord, D::Error>
where
    D: Deserializer<'de>,
{
    let word = String::deserialize(deserializer)?;
    KindWord::deserialize(word.into_deserializer())
}

/// Returns the refusal of a list that is not in the form.
fn malformed(error: serde_json::Error) -> Refusal {
    // The message can hold a field or a word as the list has it.
    let reason = escape::text(error.to_string().as_bytes());
    Refusal::new(format!("the list has a wrong form: {reason}"))
}
