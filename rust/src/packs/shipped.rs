//! Takes the shipped packs into the program.

use super::{Collection, Pack};

/// A line for every version of each pack ever shipped: the pack's name and the checksum, oldest first.
/// No released version is ever taken out, since its checksum shows that nobody has changed a copy of it.
const CHECKSUMS: &str = include_str!("checksums.txt");

/// Returns the content of a file among the shipped packs.
macro_rules! shipped {
    ($file:literal) => {
        include_bytes!(concat!("shipped/", $file))
    };
}

impl Collection {
    /// Returns the packs that this version of tenter ships.
    pub fn shipped() -> Self {
        Self(vec![
            pack(
                "claude",
                shipped!("claude.yaml"),
                &[
                    ("false-login.json", shipped!("claude/false-login.json")),
                    ("settings.json", shipped!("claude/settings.json")),
                    ("start.json", shipped!("claude/start.json")),
                    ("tent-text.md", shipped!("claude/tent-text.md")),
                ],
            ),
            pack("default", shipped!("default.yaml"), &[]),
            pack("dotnet", shipped!("dotnet.yaml"), &[]),
            pack("git", shipped!("git.yaml"), &[]),
            pack("go", shipped!("go.yaml"), &[]),
            pack("node", shipped!("node.yaml"), &[]),
            pack("python", shipped!("python.yaml"), &[]),
            pack("rust", shipped!("rust.yaml"), &[]),
        ])
    }
}

/// Returns the shipped pack with its checksums.
fn pack(
    name: &'static str,
    file: &'static [u8],
    folder: &'static [(&'static str, &'static [u8])],
) -> Pack {
    let versions = CHECKSUMS.lines().filter_map(|line| line.split_once(' '));
    Pack {
        name,
        file,
        folder,
        checksums: versions
            .filter(|(of, _)| *of == name)
            .map(|(_, sum)| sum)
            .collect(),
    }
}
