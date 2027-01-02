//! Reads the list of mounts that the kernel gives for a process, and what the list says about paths.

use std::collections::HashMap;

use crate::list::is_covered;

/// A line of a list of mounts.
pub struct Mounted {
    pub number: u64,
    /// The number of the mount around it.
    parent: u64,
    /// The major and the minor number, with a colon between.
    pub device: Vec<u8>,
    /// The path on the device of what is mounted.
    pub top: Vec<u8>,
    /// Where it is mounted.
    pub path: Vec<u8>,
    pub is_read_only: bool,
}

impl Mounted {
    /// Returns the mount that a line of the list describes, and `None` for a line that describes none.
    pub fn parse(line: &[u8]) -> Option<Self> {
        let fields: Vec<&[u8]> = line.split(|&byte| byte == b' ').collect();
        // Others follow.
        let [number, parent, device, top, path, options, ..] = fields[..] else {
            return None;
        };
        let read_number = |text| str::from_utf8(text).ok()?.parse().ok();
        Some(Self {
            number: read_number(number)?,
            parent: read_number(parent)?,
            device: device.to_vec(),
            top: unescape(top),
            path: unescape(path),
            is_read_only: options
                .split(|&byte| byte == b',')
                .any(|option| option == b"ro"),
        })
    }

    /// Returns the path on the device of what lies at `path`, which must lie in the mount.
    pub fn top_of(&self, path: &[u8]) -> Vec<u8> {
        let without_slash = |path: &[u8]| path.strip_suffix(b"/").unwrap_or(path).len();
        let below = &path[without_slash(&self.path)..];
        if below.is_empty() {
            return self.top.clone();
        }
        [&self.top[..without_slash(&self.top)], below].concat()
    }

    /// Reports whether `other`, mounted in this one, shows what this one shows at that path without it.
    fn already_shows(&self, other: &Self) -> bool {
        self.number != other.number
            && self.device == other.device
            && is_covered(&other.path, &self.path)
            && self.top_of(&other.path) == other.top
    }
}

/// Reports whether the mounts of the list may show one file or folder at two paths.
/// A mount that lies over the very path it shows is no second path.
/// A list with a line that describes no mount counts as one that may.
pub fn may_show_twice(list: &[u8]) -> bool {
    let lines = list.split(|&byte| byte == b'\n');
    let lines = lines.filter(|line| !line.is_empty());
    let Some(mounts) = lines.map(Mounted::parse).collect::<Option<Vec<_>>>() else {
        return true;
    };
    let by_number: HashMap<u64, &Mounted> =
        mounts.iter().map(|mount| (mount.number, mount)).collect();
    let adds_path = |mount: &&Mounted| {
        let around = by_number.get(&mount.parent);
        !around.is_some_and(|around| around.already_shows(mount))
    };
    let shown: Vec<&Mounted> = mounts.iter().filter(adds_path).collect();
    shown.iter().enumerate().any(|(at, one)| {
        shown.iter().enumerate().any(|(other_at, other)| {
            at != other_at && one.device == other.device && is_covered(&other.top, &one.top)
        })
    })
}

/// Returns a path from a list of mounts as it is on the disk, with each `\` and three octal digits turned into its byte.
fn unescape(text: &[u8]) -> Vec<u8> {
    let mut path = Vec::with_capacity(text.len());
    let mut rest = text;
    while let [first, after @ ..] = rest {
        if let [
            b'\\',
            a @ b'0'..=b'3',
            b @ b'0'..=b'7',
            c @ b'0'..=b'7',
            after @ ..,
        ] = rest
        {
            path.push((a - b'0') << 6 | (b - b'0') << 3 | (c - b'0'));
            rest = after;
        } else {
            path.push(*first);
            rest = after;
        }
    }
    path
}
