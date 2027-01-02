//! Does `tenter learn`, which runs a program once in a looser tent, watches what it uses, and proposes a pack for it.
//!
//! `strace` runs in the tent and not outside, so that nothing outside handles a process of the tent,
//! and no lock of the tent is loosened for it.

use std::collections::BTreeSet;
use std::env;
use std::ffi::{OsStr, OsString};
use std::fs::File;
use std::io::{self, Write};
use std::os::fd::AsRawFd;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::process::{self, ExitCode};
use std::thread;

use jiff::Timestamp;
use rustix::fs::{Access, CWD, Mode, access, mkfifoat};
use rustix::process::Signal;

use super::output::{readable, tell, warn};
use super::requests::warn_of;
use super::run::{
    Asked, Ready, Start, maker_of, prepare_process, refuse_maker, remove_record, text,
};
use super::sources::open_sources;
use super::starting::Outside;
use super::{Machine, user};
use crate::NOT_STARTED;
use crate::ask::Bounds;
use crate::camp::{Camp, Camps, OwnTent};
use crate::camp_path::POLICY_NAME;
use crate::decide::Looser;
use crate::doors::door::beside::run_beside;
use crate::kernel::{self, Action};
use crate::learn::{Ground, Proposal, Uses, read_uses};
use crate::list::{Program, Text};
use crate::log;
use crate::look_up::{as_path, clean, find_program, full_folders, look_up, name_of};
use crate::packs::Collection;
use crate::records_folder::{RecordsFolder, make_folder_in, write_new_file};
use crate::refusal::Refusal;
use crate::tent::code_of;

/// The program that watches the calls of another one.
const WATCHER: &str = "strace";

/// The pipe in the socket folder of the tent that the watcher writes in.
const PIPE: &str = "uses";

/// Where the folder with that pipe lies in the tent.
const PIPE_FOLDER: &str = "/run/tenter/sockets";

/// What the watcher gets before the name of the pipe.
/// It runs apart from the program, which so keeps its parent, its signals and its exit code,
/// and it writes every text in hexadecimal digits, so that no name can pass for another line.
const WATCHER_OPTIONS: [&str; 13] = [
    "-DDD",
    "-f",
    "--seccomp-bpf",
    "-qqq",
    "-y",
    "-xx",
    "-s",
    "0",
    "-e",
    "trace=%file,%process,fchdir",
    "-e",
    "signal=none",
    "-o",
];

/// The folder in `.tenter` that the proposals are kept in.
const LEARNED_FOLDER: &str = "learned";

/// The most signs of a program's name that the name of its pack has.
const LONGEST_NAME: usize = 60;

/// The most things without a line that are named one by one.
const MOST_LEFT_OUT: usize = 10;

/// The signals that end a program and that are passed on while one runs.
const PASSED_ON: [Signal; 4] = [Signal::INT, Signal::QUIT, Signal::TERM, Signal::HUP];

const SECONDS_OF_DAY: i64 = 24 * 60 * 60;

/// What the network log says about the addresses of one tent.
#[derive(Default)]
struct Reached {
    /// The addresses that the tent was let through to.
    addresses: BTreeSet<String>,
    /// Whether some of what was asked for while the tent ran has no line of its own.
    can_lack: bool,
    /// Whether requests of that time have lines that name no tent.
    has_unnamed: bool,
}

/// Runs the program in a looser tent of its own, proposes a pack for it, and returns the exit code of the program.
/// The program has a name that is not empty.
pub fn learn(
    camps: &Camps,
    machine: &Machine,
    program: &OsStr,
    arguments: &[OsString],
) -> Result<ExitCode, Refusal> {
    prepare_process()?;
    let asked = Asked {
        program,
        arguments,
        only_write: Vec::new(),
        without: Vec::new(),
        label: None,
    };
    let start = Start::new(camps, machine, &asked)?;
    let watcher = find_watcher()?;
    let looser = looser_for(program, &start.folder)?;
    let (bounds, ready) = prepare_lists(&start, looser)?;
    tell(
        b"this one tent is looser than others: every address on the internet is open to it, and all of /usr for reading",
    );
    tell(b"it has no login, no command under outside and no git door");
    let began = Timestamp::now();
    let own = start.add_tent(&ready)?;
    let name = own.name().to_owned();
    let watched = Program {
        name: text(WATCHER.into()),
        path: Some(text(watcher.into_os_string().into_encoded_bytes())),
        arguments: watcher_arguments(program, arguments),
    };
    let ran = run_watched(&start, machine, ready, &own, watched);
    // The program that made the tent has removed the record, unless it never ran or was killed.
    remove_record(own, camps);
    let (code, uses) = ran?;
    if uses.has_calls {
        let user = user::name_of(machine.user_number)?;
        let ground = Ground {
            bounds: &bounds,
            project_folder: &start.camp.path,
            user: user.as_bytes(),
        };
        let reached = reached_by(&start.camp, &name, began)?;
        let proposal = Proposal::of(&uses, &reached.addresses, &ground);
        report(&proposal, &uses, &reached, code, program, &start.camp)?;
    } else if code != NOT_STARTED {
        warn(b"tenter saw nothing of what the program used, so it proposes nothing");
    }
    Ok(code.into())
}

/// Returns where the program that watches others lies, and says what to install when it is missing.
fn find_watcher() -> Result<PathBuf, Refusal> {
    find_in_path(OsStr::new(WATCHER)).ok_or_else(|| {
        Refusal::new(format!(
            "tenter learn watches the program with {WATCHER}, and no folder in PATH has it: \
             install the package {WATCHER}"
        ))
    })
}

/// Returns where `PATH` leads to for the name, before any link is followed.
fn find_in_path(name: &OsStr) -> Option<PathBuf> {
    let folders = full_folders(env::var_os("PATH").unwrap_or_default().as_bytes());
    find_program(&folders, name)
}

/// Returns what the tent opens beyond an ordinary one, and refuses a path at which no program can be started.
fn looser_for(program: &OsStr, folder: &Path) -> Result<Looser, Refusal> {
    let opened = if program.as_bytes().contains(&b'/') {
        full_path_of_program(program, folder)?
    } else {
        program.to_owned()
    };
    Ok(Looser {
        programs: vec![text(opened.into_encoded_bytes()), text(WATCHER.into())],
    })
}

/// Returns the full path of the program that the path names from the folder,
/// and refuses one where no file lies that this user can start.
fn full_path_of_program(program: &OsStr, folder: &Path) -> Result<OsString, Refusal> {
    let shown = readable(program.as_bytes());
    let path = clean(folder.join(program).as_os_str().as_bytes());
    let found = look_up(&path)
        .ok()
        .filter(|found| as_path(&found.path).is_file())
        .ok_or_else(|| Refusal::new(format!("there is no program {shown}")))?;
    access(as_path(&found.path), Access::EXEC_OK).map_err(|_| {
        Refusal::new(format!(
            "{shown} cannot be started: you have no right to execute it"
        ))
    })?;
    Ok(path.into_os_string())
}

/// Returns what an ordinary tent started here opens and closes, and what the looser one is made from.
/// It refuses a program that the looser tent cannot start.
fn prepare_lists(start: &Start, looser: Looser) -> Result<(Bounds, Ready), Refusal> {
    let outside = Outside::find();
    let mut question = start.question(&outside)?;
    let ordinary = {
        let (_lock, read) = open_sources(&start.camp, &question)?;
        if let Err(refused) = &read.list {
            return Err(Refusal::new(readable(&refused.words())));
        }
        Bounds::of_policy(read).expect("the list is there")
    };
    let wanted = looser.programs.clone();
    question.looser = Some(looser);
    let (_lock, read) = open_sources(&start.camp, &question)?;
    let ready = start.ready(&question, read, outside)?;
    for program in &wanted {
        let name = program.as_bytes();
        let is_path = name.starts_with(b"/");
        let is_open = if is_path {
            look_up(as_path(name)).is_ok_and(|found| ready.list.can_read(&found))
        } else {
            // A script of the policy is found in the tent's own folders.
            let mut listed = ready.list.programs.iter();
            listed.any(|listed| listed.name.as_bytes() == name)
                || ready.list.program_in_search_path(name).is_some()
        };
        if !is_open {
            let is_missing = !is_path && find_in_path(OsStr::from_bytes(name)).is_none();
            let name = readable(name);
            if is_missing {
                return Err(Refusal::new(format!(
                    "no folder in PATH has the program {name}"
                )));
            }
            return Err(Refusal::new(format!(
                "the policy closes {name}, which tenter learn needs here: tenter show says which line does"
            )));
        }
    }
    Ok((ordinary, ready))
}

/// Returns the arguments with which the watcher starts the program.
fn watcher_arguments(program: &OsStr, arguments: &[OsString]) -> Vec<Text> {
    let pipe = format!("{PIPE_FOLDER}/{PIPE}");
    let own = WATCHER_OPTIONS
        .map(str::to_owned)
        .into_iter()
        .chain([pipe, "--".to_owned()]);
    let given = [program]
        .into_iter()
        .chain(arguments.iter().map(OsString::as_os_str));
    own.map(String::into_bytes)
        .chain(given.map(|argument| argument.as_bytes().to_vec()))
        .map(text)
        .collect()
}

/// Runs the watcher in the tent, and returns the exit code and what the program used.
fn run_watched(
    start: &Start,
    machine: &Machine,
    ready: Ready,
    own: &OwnTent,
    watched: Program,
) -> Result<(u8, Uses), Refusal> {
    let failed = |error: io::Error| Refusal::because("what the program uses cannot be read", error);
    let pipe = own.socket_folder().join(PIPE);
    mkfifoat(CWD, &pipe, Mode::RUSR | Mode::WUSR).map_err(|error| failed(error.into()))?;
    // While this process can write in the pipe too, neither opening it nor reading ends before the tent is gone.
    let writing = File::options()
        .read(true)
        .write(true)
        .open(&pipe)
        .map_err(failed)?;
    let reading = File::open(&pipe).map_err(failed)?;
    start.have_served(own)?;
    let list_file = start.hand_over(ready.list, &ready.makers, own, watched)?;
    let folder = start.folder.as_os_str().as_bytes();
    let before = actions_at_signals()?;
    let (ended, uses) = thread::scope(|scope| {
        let reader = scope.spawn(|| read_uses(reading, folder));
        let lock = own.lock().as_raw_fd();
        let maker = maker_of(machine, &list_file);
        let ended = run_beside(|| kernel::start_in_this_group(maker, &[lock]));
        drop(writing);
        (ended, reader.join().expect("the reader does not panic"))
    });
    // The program is gone, so from here on a signal is for this process alone.
    for (signal, action) in PASSED_ON.into_iter().zip(&before) {
        kernel::set_action(signal, action).map_err(failed)?;
    }
    let ended = ended.map_err(|error| refuse_maker(machine, error))?;
    Ok((code_of(ended), uses.map_err(failed)?))
}

/// Returns what each signal that is passed on does to this process, which stays as it is.
fn actions_at_signals() -> Result<Vec<Action>, Refusal> {
    let actions = PASSED_ON.into_iter().map(|signal| {
        let now = kernel::set_action(signal, &Action::DEFAULT)?;
        kernel::set_action(signal, &now)?;
        Ok(now)
    });
    actions
        .collect::<io::Result<_>>()
        .map_err(|error| Refusal::because("a signal cannot be set", error))
}

/// Returns what the network log says about the tent with the name, which ran from the moment `began`.
fn reached_by(camp: &Camp, tent: &OsStr, began: Timestamp) -> Result<Reached, Refusal> {
    let mut reached = Reached::default();
    let read = log::read(&camp.records_folder(), |line| {
        match line {
            Ok(line) => reached.take(line, tent, began),
            Err(fault) => warn_of(&fault),
        }
        Ok(())
    });
    read.map_err(|error| Refusal::because("the network log cannot be read", error))?;
    Ok(reached)
}

impl Reached {
    /// Takes in one line of the log, for the tent with the name, which ran from the moment `began`.
    fn take(&mut self, line: log::Line, tent: &OsStr, began: Timestamp) {
        let day = |time: Timestamp| time.as_second().div_euclid(SECONDS_OF_DAY);
        // A file that was full before the tent ran counts the requests of the rest of that day too.
        self.can_lack |= line.is_full && day(line.time) >= day(began);
        if OsStr::new(&line.tent) == tent {
            self.can_lack |= line.counts.is_some();
            if log::is_sent_on(&line.outcome) {
                self.addresses.insert(line.address);
            }
        } else if line.tent.is_empty() && line.time >= began {
            self.can_lack |= line.counts.is_some();
            self.has_unnamed |= !line.folder.is_empty();
        }
    }
}

/// Tells the user what the program needs, and keeps the pack for it when there is any.
fn report(
    proposal: &Proposal,
    uses: &Uses,
    reached: &Reached,
    code: u8,
    program: &OsStr,
    camp: &Camp,
) -> Result<(), Refusal> {
    for place in &proposal.logins {
        tell(format!("not proposed, since logins often lie there: ~/{place}").as_bytes());
    }
    for (what, reason) in proposal.left_out.iter().take(MOST_LEFT_OUT) {
        tell(&[b"not proposed: ", what.as_slice(), b" ", reason.as_bytes()].concat());
    }
    if let Some(more) = proposal.left_out.len().checked_sub(MOST_LEFT_OUT + 1) {
        tell(format!("not proposed: {} more", more + 1).as_bytes());
    }
    if uses.is_cut_off {
        warn(b"the program used more than tenter keeps, so the proposal can lack something");
    }
    if reached.has_unnamed {
        warn(
            b"the proxy of this camp does not log which tent asked, so the proposal can lack \
              addresses: run tenter down and tenter up, and then tenter learn again",
        );
    } else if reached.can_lack {
        warn(b"the network log only counts some requests, so the proposal can lack addresses");
    }
    if proposal.needs_git {
        tell(b"the program starts git: add git under packs in the policy");
    }
    if proposal.is_empty() {
        let has_more = proposal.needs_git
            || reached.can_lack
            || reached.has_unnamed
            || !(proposal.logins.is_empty() && proposal.left_out.is_empty());
        tell(if has_more {
            b"there is nothing for a pack to open".as_slice()
        } else {
            b"nothing more is needed: a tent of this camp opens all that the program used"
        });
    } else {
        propose(proposal, program, camp)?;
    }
    if proposal.was_lacking {
        tell(
            b"the program lacked something that this opens, and may have stopped early: \
              open it, and run tenter learn again",
        );
    } else if code != 0 {
        let words = format!(
            "the program ended with the exit code {code}, and may have stopped early: \
             then run tenter learn again once you have mended that"
        );
        tell(words.as_bytes());
    }
    Ok(())
}

/// Prints the pack, keeps it in the `.tenter` folder, and says where the user can put it.
fn propose(proposal: &Proposal, program: &OsStr, camp: &Camp) -> Result<(), Refusal> {
    let pack = proposal.pack();
    let name = pack_name(program);
    let file_name = format!("{name}.yaml");
    let records = RecordsFolder {
        path: camp.records_folder(),
    };
    let file = records.path.join(LEARNED_FOLDER).join(&file_name);
    let unfinished = format!(".{file_name}.{}", process::id());
    // Nobody is left to read it when the errors have no reader, and the file still has it.
    let _ = io::stderr().write_all(pack.as_bytes());
    records
        .make()
        .and_then(|folder| make_folder_in(&folder, LEARNED_FOLDER))
        .and_then(|folder| write_new_file(&folder, &file_name, &unfinished, pack.as_bytes()))
        .map_err(|error| Refusal::because(&readable(file.as_os_str().as_bytes()), error))?;
    tell(&[b"this pack is kept in ", file.as_os_str().as_bytes()].concat());
    let tenter_folder = as_path(&camp.tenter_folder);
    let place = tenter_folder.join("packs").join(&file_name);
    let policy = tenter_folder.join(OsStr::from_bytes(POLICY_NAME));
    let words: [&[u8]; 7] = [
        b"to use it, copy it to ",
        place.as_os_str().as_bytes(),
        b" and add ",
        name.as_bytes(),
        b" under packs in ",
        policy.as_os_str().as_bytes(),
        b"; when that pack is there already, add these lines to it",
    ];
    tell(&words.concat());
    Ok(())
}

/// Returns the name of a pack for the program, which none of the shipped packs has.
fn pack_name(program: &OsStr) -> String {
    let full = String::from_utf8_lossy(name_of(program.as_bytes())).into_owned();
    let signs = full.chars().map(|sign| {
        let is_plain = sign.is_ascii_alphanumeric() || "._-".contains(sign);
        if is_plain { sign } else { '-' }
    });
    let name: String = signs
        .skip_while(|sign| !sign.is_ascii_alphanumeric())
        .take(LONGEST_NAME)
        .collect();
    if name.is_empty() {
        return "program".to_owned();
    }
    let shipped = Collection::shipped();
    if shipped.0.iter().any(|pack| pack.name == name) {
        return format!("my-{name}");
    }
    name
}
