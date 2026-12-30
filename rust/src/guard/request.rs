//! Reads a request to the git guard, and says which requests the guard takes.

use std::io::{ErrorKind, Read};

use serde::Deserialize;

use crate::door::{Command, Work};
use crate::list::Object;
use crate::listening::LONGEST_SENDING;
use crate::shim::request::{FORM_VERSION, LONGEST_REQUEST, Request};

/// The most bytes of one path.
const LONGEST_PATH: usize = 1 << 16;

/// The most bytes of all paths that git gets as arguments. Linux bounds each of them, and all of them together.
pub(super) const LONGEST_ARGUMENTS: usize = 1 << 19;

/// What an argument takes beyond its text: Linux counts its end and the number that leads to it too.
const PER_ARGUMENT: usize = 16;

/// The version of a request, whose rest can have any form when it is another one than the guard's.
#[derive(Deserialize)]
struct Version {
    version: Option<i64>,
}

/// A request that the guard takes.
pub struct Taken {
    request: Request,
    command: &'static Command,
}

impl Taken {
    /// Reports whether the request is for a commit with options that git refuses together.
    /// Paths beside `--all` count as such.
    pub fn contradicts_itself(&self) -> bool {
        self.request.contradicts_itself()
    }

    /// Returns the request itself.
    pub(super) fn request(&self) -> &Request {
        &self.request
    }

    /// Returns the command that the request is for.
    pub(super) fn command(&self) -> &'static Command {
        self.command
    }
}

impl Request {
    /// Reports whether the option is among those of the request.
    pub(super) fn has(&self, wanted: &str) -> bool {
        self.count_of(&[wanted]) > 0
    }

    /// Returns how many of the options of the request are among those wanted.
    fn count_of(&self, wanted: &[&str]) -> usize {
        let options = self.options.iter();
        options
            .filter(|option| wanted.contains(&option.as_str()))
            .count()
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

/// Returns how many bytes a path takes as an argument of git.
pub(super) fn argument_size(path: &[u8]) -> usize {
    path.len() + PER_ARGUMENT
}

/// Reads the one request that comes from a tent, and refuses one for a command, an option or a combination
/// that the guard does not take. The words of a refusal hold text of the agent as it is, so it is not safe to print.
pub fn read_request(from: impl Read) -> Result<Taken, Vec<u8>> {
    let request = read_form(from)?;
    let command = check(&request)?;
    Ok(Taken { request, command })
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

/// Returns the command of the request, and refuses a request that the guard does not take.
fn check(request: &Request) -> Result<&'static Command, String> {
    let name = &request.command;
    let command = Command::in_form(name, !request.paths.is_empty())
        .ok_or_else(|| format!("the git guard takes no command {name}"))?;
    let taken = command.plain_options();
    if let Some(option) = request.options.iter().find(|one| !taken.contains(one)) {
        return Err(format!(
            "the git guard does not take git {name} {option}: it takes {}",
            taken.join(", ")
        ));
    }
    check_paths(request, command)?;
    let names = [
        (&request.source, command.takes_commit(), "commit"),
        (&request.new_name, command.takes_new_name(), "new name"),
    ];
    for (given, is_taken, what) in names {
        let Some(given) = given else {
            continue;
        };
        if !is_taken {
            return Err(format!("git {name} takes no {what}"));
        }
        let given = given.as_bytes();
        if given.contains(&0) || given.len() > LONGEST_PATH {
            return Err("the name of the commit or branch holds a zero byte or is too long".into());
        }
    }
    let fault = fault_of(request, command);
    fault.map_or(Ok(command), |fault| Err(format!("git {name} {fault}")))
}

/// Returns what is missing in the request, or cannot stand together in it, as it goes on after the command.
/// Its options, paths and names must be those that the command takes.
fn fault_of(request: &Request, command: &Command) -> Option<&'static str> {
    let has_name = request.new_name.is_some();
    let has_source = request.source.is_some();
    match command.work {
        Work::Commit if request.message.is_none() && !request.has("--dry-run") => {
            Some("needs its message on the command line through the git door: give it with -m")
        }
        Work::Reset if request.count_of(&["--soft", "--mixed", "--hard"]) > 1 => {
            Some("takes only one of --soft, --mixed and --hard")
        }
        Work::GoTo if has_name && request.has("--detach") => {
            Some("does not take --detach with a new branch")
        }
        Work::GoTo if !has_name && !has_source && !request.has("--detach") => {
            Some("needs the name of a branch or a commit")
        }
        Work::Branch | Work::Tag if !has_name => Some("needs a name through the git door"),
        Work::Tag if request.has("--annotate") && request.message.is_none() => {
            Some("-a needs its message on the command line: give it with -m")
        }
        Work::Pick | Work::Revert if request.has("--quit") == has_source => {
            Some("takes either one commit or --quit")
        }
        Work::Clean if request.count_of(&["--force", "--dry-run"]) == 0 => {
            Some("needs -f to remove files, or -n to show which it would remove")
        }
        Work::Clean if request.count_of(&["--force"]) > 1 => Some("takes -f only once"),
        Work::Merge if !request.has("--ff-only") => {
            Some("needs --ff-only: have any other merge done outside the tent")
        }
        Work::Merge if !has_source => Some("needs the branch or commit to merge"),
        _ => None,
    }
}

/// Refuses a request whose paths the guard does not take.
fn check_paths(request: &Request, command: &Command) -> Result<(), String> {
    if !request.paths.is_empty() && !command.takes_paths() {
        return Err(format!("git {} takes no paths", command.name));
    }
    let mut as_arguments = 0;
    for path in &request.paths {
        let path = path.as_bytes();
        if path.contains(&0) {
            return Err("a path holds a zero byte".into());
        }
        if path.len() > LONGEST_PATH {
            return Err(format!("a path holds more than {LONGEST_PATH} bytes"));
        }
        let spec = super::pathspecs::read_pathspec(path);
        // Git would match such a path by other attributes while the guard asks than while the command runs.
        // A move takes its paths as they are written.
        if spec.has_attributes && command.work != Work::Move {
            return Err(format!(
                "git {} does not take {}, which picks files by their attributes: name the files instead",
                command.name,
                String::from_utf8_lossy(path)
            ));
        }
        if spec.excludes {
            as_arguments += argument_size(path);
        }
    }
    if as_arguments > LONGEST_ARGUMENTS {
        return Err(format!(
            "the paths that exclude take more than {LONGEST_ARGUMENTS} bytes: name the files to take instead"
        ));
    }
    Ok(())
}
