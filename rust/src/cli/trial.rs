//! Tries whether this machine can make tents, with a tent that has no program,
//! and whether the program that carries the network traffic fits together with this one.

use std::fs::File;
use std::io::{self, ErrorKind, Read, Write};
use std::os::fd::AsFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;
use std::process::{Command, ExitStatus, Stdio};
use std::thread;
use std::time::Instant;

use super::Machine;
use super::output::readable;
use super::starting::full_path;
use crate::camp::TriedTent;
use crate::ending::{OUTCOME_FILE, advice_for_machine, advice_on_low_limit, read_outcome};
use crate::finished::MemoryLimit;
use crate::helper::{Helper, Undone};
use crate::list::ForTent;
use crate::refusal::Refusal;
use crate::{kernel, make};

/// The file in a tent's folder with the list that the tent is made from.
pub const HANDED_LIST_FILE: &str = "handed-list";

/// Has the program at the path make the tent and end it again, and says what the machine lacks when that fails.
/// The folder is that of the tent, and must be empty but for its lock.
/// The kernel must keep the exit statuses of this process's children.
pub fn try_tent(maker: &Path, tent: ForTent, folder: &Path) -> Result<(), Refusal> {
    let outcome_file = folder.join(OUTCOME_FILE);
    let list_file = folder.join(HANDED_LIST_FILE);
    let limit = tent.finished.memory.clone();
    let content = tent.written_to_try(&full_path(outcome_file.as_os_str().as_bytes().to_vec())?);
    write_new(&list_file, &content).map_err(|error| {
        let path = readable(list_file.as_os_str().as_bytes());
        Refusal::because(&path, error)
    })?;
    let ran = run_maker(maker, &list_file);
    match read_outcome(&outcome_file) {
        Ok(Ok(_)) => Ok(()),
        Ok(Err(refusal)) => Err(with_advice(refusal, limit.as_ref())),
        Err(error) if error.kind() == ErrorKind::NotFound => Err(Refusal::because(
            "this machine was not tried",
            why_nothing_told(ran),
        )),
        Err(error) => {
            let path = readable(outcome_file.as_os_str().as_bytes());
            Err(Refusal::because(&path, error))
        }
    }
}

/// Starts the program that carries the network traffic, waits until it is ready, and ends it again.
/// It returns the commit that the program says it was built from, when it says one.
/// The program gets the folder given as that of its camp, and leaves its files there. `records` is the `.tenter` folder.
/// The kernel must keep the exit statuses of this process's children.
pub fn try_proxy(
    machine: &Machine,
    tried: &TriedTent,
    records: &Path,
) -> Result<Option<Vec<u8>>, Refusal> {
    let program = &machine.programs.proxy;
    let refuse = |reason: &[u8]| {
        let program = readable(program.as_os_str().as_bytes());
        let what = format!("{program} cannot carry the network traffic of the tents");
        Refusal::because(&what, readable(reason.trim_ascii_end()))
    };
    let failed = |error: io::Error| refuse(error.to_string().as_bytes());
    let mut command = vec![program.clone().into_os_string()];
    command.extend(machine.proxy_arguments.iter().cloned());
    command.extend([tried.folder.clone().into(), records.into()]);
    let waits = machine.proxy_waits;
    let started = Helper::start(&command, tried.lock.as_fd(), waits, |_| {});
    let (proxy, voice) = started.map_err(failed)?;
    let answered = thread::scope(|scope| {
        // It serves no tent here, so nothing that it asks needs an answer.
        thread::Builder::new().spawn_scoped(scope, || voice.follow(&proxy, |_| Ok(())))?;
        let answered = proxy.wait_until_ready();
        proxy.end(Instant::now() + waits.end);
        Ok(answered)
    });
    match answered.map_err(failed)? {
        Ok(()) => Ok(proxy.commit()),
        Err(Undone::Because(reason)) => Err(refuse(&reason)),
        Err(Undone::CalledOff) => unreachable!("nothing here calls the waits off"),
    }
}

/// Puts the content in a new file at the path, which only the user can read.
pub fn write_new(path: &Path, content: &[u8]) -> io::Result<()> {
    let mut options = File::options();
    let mut file = options
        .write(true)
        .create_new(true)
        .mode(0o600)
        .open(path)?;
    file.write_all(content)
}

/// Runs the program at the path with the list, and returns what it wrote and how it ended.
/// The kernel kills it when the thread that calls this has ended.
fn run_maker(maker: &Path, list_file: &Path) -> io::Result<(Vec<u8>, ExitStatus)> {
    let (mut said, errors) = io::pipe()?;
    let mut command = Command::new(maker);
    command
        .arg(make::WORD)
        .arg(list_file)
        .stdin(Stdio::null())
        .stdout(errors.try_clone()?)
        .stderr(errors);
    let mut child = kernel::start_with_files(command, &[], || Ok(()))?;
    let mut written = Vec::new();
    said.read_to_end(&mut written)?;
    Ok((written, child.wait()?))
}

/// Returns why a program that ran so did not tell how the tent went.
fn why_nothing_told(ran: io::Result<(Vec<u8>, ExitStatus)>) -> String {
    let (said, ended) = match ran {
        Ok(ran) => ran,
        Err(error) => return error.to_string(),
    };
    let said = said.trim_ascii();
    let reason = said.strip_prefix(b"tenter: error: ").unwrap_or(said);
    if !reason.is_empty() {
        return readable(reason);
    }
    if ended.success() {
        return "the program that makes the tents told nothing".to_owned();
    }
    ended.to_string()
}

/// Returns the refusal with what the user can do, when the limit on memory or the machine is to blame.
fn with_advice(refusal: Refusal, limit: Option<&MemoryLimit>) -> Refusal {
    let on_limit = limit.and_then(|limit| advice_on_low_limit(&refusal, limit));
    let advice = on_limit.or_else(|| match &refusal {
        Refusal::Bwrap { said } => advice_for_machine(said).map(str::to_owned),
        _ => None,
    });
    match advice {
        Some(advice) => Refusal::because(&refusal.to_string(), advice),
        None => refusal,
    }
}
