//! The group of processes that a tent with a limit on its memory runs in.
//! The user's systemd makes it and sets the limit, and the kernel counts what the whole tent uses.

use std::env;
use std::ffi::{OsStr, OsString};
use std::fs::{self, File};
use std::io::{self, ErrorKind, Read};
use std::os::fd::{IntoRawFd, OwnedFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixStream;
use std::os::unix::process::CommandExt;
use std::path::{Component, Path, PathBuf};
use std::process::{Command, ExitCode};

use rustix::process::Pid;

use crate::ending::MetLimit;
use crate::first::Message;
use crate::kernel;
use crate::list::{FullPath, GROUPS, List};
use crate::refusal::Refusal;

/// The first argument that has this program's file wait in the new group, and then become the program that makes the tent.
/// The number of the program's own open file, that of the socket to the one outside,
/// and the program with its arguments follow it.
pub const WORD: &str = "start-in-the-group";

/// What the user can do on a machine where no limit can be set.
pub const WAY_ROUND_LIMIT: &str = "take the line memory out of the policy to start tents without a limit, \
     and in a container such as Docker, set the limit on the container";

/// The file in the folder of a group with the most memory that it may use.
const MOST_MEMORY: &str = "memory.max";

/// The variables that lead to the user's systemd.
const WAY_TO_SYSTEMD: [&str; 2] = ["XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"];

/// More memory than one of tenter's own processes in a tent uses, in bytes.
const OWN_NEED: u64 = 16 << 20;

/// The limit that a tent gets, and what sets it.
pub struct Limit {
    systemd_run: FullPath,
    /// The lower one of the limit in the list and that of this process.
    bytes: u64,
    /// The limit of this process, when it is the lower one.
    of_starter: Option<u64>,
    /// The folder of the group that this process is in.
    starter_group: PathBuf,
}

impl Limit {
    /// Returns the limit that the tent of the list gets, which is never above one that this process has itself.
    /// A list without a limit gives nothing, and nothing is then looked up.
    pub fn of(list: &List) -> Result<Option<Self>, Refusal> {
        let (Some(asked), Some(systemd_run)) = (list.finished.memory, &list.systemd_run) else {
            return Ok(None);
        };
        let failed = |error| refuse(&format!("the limits here cannot be read: {error}"));
        let starter_group = group_of("self").map_err(failed)?;
        let of_starter = lowest_limit(&starter_group)
            .map_err(failed)?
            .filter(|&most| most < asked);
        Ok(Some(Self {
            systemd_run: systemd_run.clone(),
            bytes: of_starter.unwrap_or(asked),
            of_starter,
            starter_group,
        }))
    }

    /// Returns the command that starts `program` in a group of its own with the limit, once it is told to go on.
    /// Arguments that are added go to the program, which gets no variables.
    /// The numbers are those that the open file of this program and the socket have in the new process.
    pub fn command(&self, own_file: &str, socket: &str, program: &OsStr) -> Command {
        let mut command = Command::new(OsStr::from_bytes(self.systemd_run.as_bytes()));
        command
            .args(["--user", "--scope", "--quiet", "--collect"])
            .args(["--no-ask-password", "--description=a tent of tenter"])
            // Otherwise systemd ends the whole group at the limit, and a desktop warns about it.
            .args(["--property", "OOMPolicy=continue"])
            .args(["--property", "MemorySwapMax=0"])
            .arg(format!("--property=MemoryMax={}", self.bytes))
            .arg("--")
            .arg(format!("/proc/self/fd/{own_file}"))
            .args([WORD, own_file, socket])
            .arg(program)
            .env_clear();
        for name in WAY_TO_SYSTEMD {
            if let Some(value) = env::var_os(name) {
                command.env(name, value);
            }
        }
        command
    }

    /// Returns the group that the process is in, and refuses when that is not a new one with the limit.
    pub fn check(&self, process: Pid) -> Result<Group, Refusal> {
        let failed = |error| refuse(&format!("the limit of its group cannot be read: {error}"));
        let folder = group_of(&process.to_string()).map_err(failed)?;
        if folder == self.starter_group {
            return Err(refuse("systemd-run gave it no group of its own"));
        }
        let read = |name| fs::read_to_string(folder.join(name)).map_err(failed);
        let (memory, swap) = (read(MOST_MEMORY)?, read("memory.swap.max")?);
        let (memory, swap) = (memory.trim_end(), swap.trim_end());
        // A systemd that may not limit memory says nothing, and starts the program without the limit.
        if memory != self.bytes.to_string() || swap != "0" {
            return Err(refuse(&format!(
                "systemd set the limit {memory} in place of {}, and {swap} on swap in place of 0, \
                 so it may have no right to limit memory here",
                self.bytes
            )));
        }
        let events = File::open(folder.join("memory.events")).map_err(failed)?;
        Ok(Group {
            events,
            of_starter: self.of_starter,
        })
    }

    /// Returns how much sooner than tenter's own processes the kernel must end the others when memory runs out,
    /// in thousandths of the limit.
    pub fn raised_score(&self) -> u16 {
        let thousandths = (OWN_NEED * 1000).div_ceil(self.bytes.max(1)).min(1000);
        u16::try_from(thousandths).expect("it is at most 1000")
    }
}

/// The group of a tent that is live. It is gone with the last process in it.
pub struct Group {
    /// Where the kernel counts what happened at the limit.
    events: File,
    of_starter: Option<u64>,
}

impl Group {
    /// Returns what the tent met of its limit, and nothing when no program was ended there.
    /// It may be asked once.
    pub fn met_limit(&self) -> Option<MetLimit> {
        let mut told = String::new();
        let ended = match (&self.events).read_to_string(&mut told) {
            Ok(_) => Some(ended_at_limit(&told)?),
            // The group is gone already.
            Err(_) => None,
        };
        Some(MetLimit {
            ended,
            of_starter: self.of_starter,
        })
    }
}

/// Returns how many processes the kernel ended at the limit of the group, and nothing when it ended none there.
/// `told` is what the group tells of its memory, as a name and a number on each line.
fn ended_at_limit(told: &str) -> Option<u64> {
    let count = |name: &str| {
        let mut lines = told.lines().filter_map(|line| line.split_once(' '));
        lines
            .find(|(named, _)| *named == name)
            .and_then(|(_, number)| number.parse::<u64>().ok())
            .filter(|&number| number > 0)
    };
    // When the memory of the whole machine runs out, the kernel ends processes too, and the limit was not met.
    count("oom").and_then(|_| count("oom_kill"))
}

/// Returns the folder of the group that the process is in. `process` is its number, or `self`.
fn group_of(process: &str) -> io::Result<PathBuf> {
    let told = fs::read(format!("/proc/{process}/cgroup"))?;
    let path = told
        .split(|&byte| byte == b'\n')
        .find_map(|line| line.strip_prefix(b"0::/"))
        .map(|path| Path::new(OsStr::from_bytes(path)))
        // A way up leads out of what is shown here, so the limits there are not known.
        .filter(|path| !path.components().any(|part| part == Component::ParentDir));
    let missing = "the kernel does not show the group of a process in the form of cgroup v2";
    path.map(|path| Path::new(GROUPS).join(path))
        .ok_or_else(|| io::Error::new(ErrorKind::Unsupported, missing))
}

/// Returns the lowest limit on memory of the group with the folder and of all groups around it, in bytes.
fn lowest_limit(group: &Path) -> io::Result<Option<u64>> {
    let mut lowest: Option<u64> = None;
    for folder in group.ancestors().take_while(|one| one.starts_with(GROUPS)) {
        let told = match fs::read_to_string(folder.join(MOST_MEMORY)) {
            // The outermost group has no limit, nor has one whose memory is not counted.
            Err(error) if error.kind() == ErrorKind::NotFound => continue,
            told => told?,
        };
        let told = told.trim_end();
        if told == "max" {
            continue;
        }
        let limit = told.parse().map_err(io::Error::other)?;
        lowest = Some(lowest.map_or(limit, |lowest| lowest.min(limit)));
    }
    Ok(lowest)
}

/// Returns the refusal of a tent whose memory cannot be limited, with the reason and the way round.
/// The reason must be safe to print.
pub fn refuse(reason: &str) -> Refusal {
    Refusal::new(format!(
        "the memory of the tent cannot be limited, as the line memory asks: {reason}: {WAY_ROUND_LIMIT}"
    ))
}

/// Says on the socket that this process is in its group, waits until it is told to go on,
/// and becomes the program, which gets the socket and no variables. It returns only when that fails.
pub fn start(
    own_file: &OsStr,
    socket: &OsStr,
    program: &OsStr,
    arguments: &[OsString],
) -> Result<ExitCode, Refusal> {
    let failed = |error| {
        let program = crate::escape::readable(program.as_bytes());
        Refusal::because(&format!("{program} cannot be started"), error)
    };
    drop(take_file(own_file).map_err(failed)?);
    let socket = UnixStream::from(take_file(socket).map_err(failed)?);
    Message::Grouped.send(&socket).map_err(failed)?;
    if !matches!(Message::read(&socket).map_err(failed)?, Message::GoOn) {
        return Err(failed(ErrorKind::InvalidData.into()));
    }
    // It stays open for the first program in the tent.
    let _ = socket.into_raw_fd();
    Err(failed(
        Command::new(program).args(arguments).env_clear().exec(),
    ))
}

/// Takes over the open file whose number the argument is.
fn take_file(number: &OsStr) -> io::Result<OwnedFd> {
    let number = number.to_str().and_then(|number| number.parse().ok());
    kernel::take_open_file(number.ok_or(ErrorKind::InvalidInput)?)
}
