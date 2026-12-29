//! The three sorts of bytes in a list, each of which stands in base64.

use std::ffi::OsStr;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde::de::Error;
use serde::{Deserialize, Deserializer, Serialize, Serializer};

/// Any bytes, such as the content of a file.
pub struct Bytes(Vec<u8>);

/// A name, a value or an argument, which holds no zero byte.
pub struct Text(Vec<u8>);

/// A path from the top folder, with no `.`, no `..`, no empty part and no zero byte.
#[derive(Clone)]
pub struct FullPath(Vec<u8>);

impl Bytes {
    /// Returns the bytes themselves.
    pub fn as_bytes(&self) -> &[u8] {
        &self.0
    }

    /// Reports whether there are none.
    pub fn is_empty(&self) -> bool {
        self.0.is_empty()
    }
}

impl From<Vec<u8>> for Bytes {
    fn from(bytes: Vec<u8>) -> Self {
        Self(bytes)
    }
}

impl Text {
    /// Returns the bytes as a text, and nothing when they hold a zero byte.
    pub fn new(bytes: Vec<u8>) -> Option<Self> {
        (!bytes.contains(&0)).then_some(Self(bytes))
    }

    /// Returns the bytes of the text.
    pub fn as_bytes(&self) -> &[u8] {
        &self.0
    }
}

impl FullPath {
    /// Returns the bytes as a path, and nothing when they break one of its rules.
    pub fn new(bytes: Vec<u8>) -> Option<Self> {
        if !bytes.starts_with(b"/") || bytes.contains(&0) {
            return None;
        }
        let path = Self(bytes);
        let is_clean = path.parts().all(|part| !matches!(part, b"" | b"." | b".."));
        (is_clean || path.as_bytes() == b"/").then_some(path)
    }

    /// Returns a path of this program's own, which must be full, with no `.`, no `..` and no empty part.
    pub fn known(path: &'static str) -> Self {
        Self(path.into())
    }

    /// Returns the bytes of the path.
    pub fn as_bytes(&self) -> &[u8] {
        &self.0
    }

    /// Returns the path as the standard library takes it.
    pub fn as_path(&self) -> &Path {
        Path::new(OsStr::from_bytes(&self.0))
    }

    /// Returns the names between the slashes. The top folder has one, which is empty.
    pub fn parts(&self) -> impl Iterator<Item = &[u8]> {
        self.0[1..].split(|&byte| byte == b'/')
    }

    /// Reports whether `inner` is this path or lies in it. It must be a full path.
    pub fn covers(&self, inner: &[u8]) -> bool {
        is_covered(inner, &self.0)
    }

    /// Reports whether this path is `outer` or lies in it. It must be a full path.
    pub fn lies_in(&self, outer: &[u8]) -> bool {
        is_covered(&self.0, outer)
    }
}

/// Reports whether the full path `inner` is the full path `outer` or lies in it.
pub fn is_covered(inner: &[u8], outer: &[u8]) -> bool {
    let above = outer.strip_suffix(b"/").unwrap_or(outer);
    inner == outer
        || inner
            .strip_prefix(above)
            .is_some_and(|rest| rest.starts_with(b"/"))
}

impl<'de> Deserialize<'de> for Bytes {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        let written = String::deserialize(deserializer)?;
        STANDARD.decode(written).map(Self).map_err(D::Error::custom)
    }
}

impl<'de> Deserialize<'de> for Text {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        let Bytes(text) = Bytes::deserialize(deserializer)?;
        Self::new(text).ok_or_else(|| D::Error::custom("a text holds a zero byte"))
    }
}

impl Serialize for Bytes {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        serializer.serialize_str(&STANDARD.encode(&self.0))
    }
}

impl Serialize for Text {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        serializer.serialize_str(&STANDARD.encode(&self.0))
    }
}

impl Serialize for FullPath {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        serializer.serialize_str(&STANDARD.encode(&self.0))
    }
}

impl<'de> Deserialize<'de> for FullPath {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        let Text(path) = Text::deserialize(deserializer)?;
        if !path.starts_with(b"/") {
            return Err(D::Error::custom("a path is not full"));
        }
        Self::new(path).ok_or_else(|| D::Error::custom("a path has an empty part, a . or a .."))
    }
}
