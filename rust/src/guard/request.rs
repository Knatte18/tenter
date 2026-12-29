//! Reads a request to the git guard, and says which requests the guard takes.

use std::io::{ErrorKind, Read};
use std::time::Duration;

use serde::Deserialize;

use crate::list::Object;
use crate::shim::request::{FORM_VERSION, LONGEST_REQUEST, Request};

/// How long a request may take to come.
pub(super) const LONGEST_SENDING: Duration = Duration::from_secs(10);

/// The most bytes of one path.
const LONGEST_PATH: usize = 1 << 16;

/// The most bytes of all paths that exclude. Linux bounds each argument of a program, and all of them together.
const LONGEST_EXCLUDING: usize = 1 << 19;

/// What an argument takes beyond its text: Linux counts its end and the number that leads to it too.
const PER_ARGUMENT: usize = 16;

/// The options that an add may have. Git gets each as it stands here.
const ADD_OPTIONS: &[&str] = &[
    "--all",
    "--update",
    "--force",
    "--dry-run",
    "--verbose",
    "--intent-to-add",
    "--chmod=+x",
    "--chmod=-x",
];

/// The options that a commit may have. Git gets each as it stands here.
const COMMIT_OPTIONS: &[&str] = &[
    "--all",
    "--include",
    "--only",
    "--quiet",
    "--signoff",
    "--no-verify",
    "--no-gpg-sign",
    "--allow-empty",
    "--dry-run",
];

/// The version of a request, whose rest can have any form when it is another one than the guard's.
#[derive(Deserialize)]
struct Version {
    version: Option<i64>,
}

/// A request that the guard takes.
pub struct Taken(Request);

impl Taken {
    /// Reports whether the request is for a commit with options that git refuses together.
    /// Paths beside `--all` count as such.
    pub fn contradicts_itself(&self) -> bool {
        self.0.contradicts_itself()
    }

    /// Returns the request itself.
    pub(super) fn request(&self) -> &Request {
        &self.0
    }
}

impl Request {
    /// Reports whether the option is among those of the request.
    pub(super) fn has(&self, wanted: &str) -> bool {
        self.options.iter().any(|option| option == wanted)
    }

    /// Reports whether the command takes files that git does not know yet.
    pub(super) fn takes_new_files(&self) -> bool {
        self.command == "add" && !self.has("--update")
    }

    /// Reports whether the request is for a commit of its paths alone.
    /// Git then takes what differs from the last commit, also what is staged already.
    pub(super) fn compares_with_head(&self) -> bool {
        self.command == "commit"
            && !self.paths.is_empty()
            && !self.has("--include")
            && !self.has("--all")
    }

    /// Reports whether the request is for a commit with options that git refuses together.
    /// Paths beside `--all` count as such.
    pub(super) fn contradicts_itself(&self) -> bool {
        if self.command != "commit" {
            return false;
        }
        let given = ["--all", "--include", "--only"]
            .into_iter()
            .filter(|option| self.has(option))
            .count();
        given > 1 || self.has("--all") && !self.paths.is_empty()
    }
}

/// Reads the one request that comes from a tent, and refuses one for a command, an option or a combination
/// that the guard does not take. The words of a refusal hold text of the agent as it is, so it is not safe to print.
pub fn read_request(from: impl Read) -> Result<Taken, Vec<u8>> {
    let request = read_form(from)?;
    check(&request)?;
    Ok(Taken(request))
}

/// Reads the request, whatever it asks for.
fn read_form(from: impl Read) -> Result<Request, String> {
    let mut content = Vec::new();
    let read = from
        .take(LONGEST_REQUEST as u64 + 1)
        .read_to_end(&mut content);
    if let Err(error) = read {
        return Err(match error.kind() {
            ErrorKind::WouldBlock | ErrorKind::TimedOut => format!(
                "the request had not come after {}s",
                LONGEST_SENDING.as_secs()
            ),
            _ => "the request was cut off".into(),
        });
    }
    if content.len() > LONGEST_REQUEST {
        return Err(format!(
            "the request holds more than {LONGEST_REQUEST} bytes"
        ));
    }
    let Ok(Object(Version { version })) = serde_json::from_slice(&content) else {
        return Err("the request is cut off or has no known form".into());
    };
    if version.and_then(|version| u64::try_from(version).ok()) != Some(FORM_VERSION) {
        return Err(
            "the git guard is of another version of tenter than this tent: \
                    someone outside must run tenter up and start a new tent"
                .into(),
        );
    }
    let Ok(Object(request)) = serde_json::from_slice(&content) else {
        return Err("the request has no known form".into());
    };
    Ok(request)
}

/// Refuses a request that the guard does not take.
fn check(request: &Request) -> Result<(), String> {
    let command = &request.command;
    let taken = match command.as_str() {
        "add" => ADD_OPTIONS,
        "commit" => COMMIT_OPTIONS,
        _ => return Err(format!("the git guard takes no command {command}")),
    };
    if let Some(option) = request
        .options
        .iter()
        .find(|option| !taken.contains(&option.as_str()))
    {
        return Err(format!(
            "the git guard does not take git {command} {option}: it takes {}",
            taken.join(", ")
        ));
    }
    let mut excluding = 0;
    for path in &request.paths {
        let path = path.as_bytes();
        if path.contains(&0) {
            return Err("a path holds a zero byte".into());
        }
        if path.len() > LONGEST_PATH {
            return Err(format!("a path holds more than {LONGEST_PATH} bytes"));
        }
        if super::pathspecs::read_pathspec(path).excludes {
            excluding += path.len() + PER_ARGUMENT;
        }
    }
    if excluding > LONGEST_EXCLUDING {
        return Err(format!(
            "the paths that exclude take more than {LONGEST_EXCLUDING} bytes: name the files to take instead"
        ));
    }
    let is_dry = request.options.iter().any(|option| option == "--dry-run");
    if command == "commit" && request.message.is_none() && !is_dry {
        return Err(
            "a commit through the git door needs its message on the command line: give it with -m"
                .into(),
        );
    }
    Ok(())
}
