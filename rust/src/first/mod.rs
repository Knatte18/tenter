//! The first program in a tent. It waits until the tent is checked from outside, sets the locks on itself,
//! and then does what the start message says.

mod messages;
mod sockets;

use std::ffi::{OsStr, OsString};
use std::io;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::os::unix::net::UnixStream;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};

use rustix::fs::{Access, access};
use rustix::process::{DumpableBehavior, set_dumpable_behavior};

use crate::list::{FullPath, Program};
use crate::{kernel, limit, rooms, stay};
pub use messages::{Arriving, Message, Role, Start};
use sockets::SocketLock;
pub use sockets::{from_landlock, is_missing};

/// The first argument that makes this program's file run as the first program in a tent.
/// The number of the open socket to whoever made the tent follows it, and then that of the one for orders, if any.
pub const WORD: &str = "first-program-in-the-tent";

/// Runs as the first program in a tent, with the sockets that have the numbers, and returns the program's exit code.
/// It does not return when it becomes the program itself.
pub fn run(sockets: &[OsString]) -> ExitCode {
    // An error here ends the socket, which tells the one outside.
    follow(sockets).map_or(ExitCode::FAILURE, ExitCode::from)
}

/// Does what comes on the first socket.
/// It gives an error once it has said why no program was started, or cannot say it.
fn follow(sockets: &[OsString]) -> io::Result<u8> {
    kernel::keep_open_files()?;
    let own_score = stay::OwnScore::open();
    // Nothing that the program starts may read the memory or the open files of this process.
    set_dumpable_behavior(DumpableBehavior::NotDumpable)?;
    let socket = take_socket(sockets.first())?;
    Message::Ready.send(&socket)?;
    let start = Start::read(&socket)?;
    let done = match sockets::close_those_outside(&start.socket_folders) {
        // The tent starts all the same on a Linux that is too old, and has the locks that are left.
        Ok(SocketLock::Set | SocketLock::Missing) => match &start.role {
            Role::Becomes => Err(become_program(&start, &socket)),
            Role::Stays => stay::run(&start, &socket, own_score),
            Role::Serves => take_socket(sockets.get(1))
                .map_err(|error| Message::not_started(&error))
                .and_then(|orders| rooms::run(start.open_files, &orders, &socket)),
        },
        Err(error) => Err(Message::not_started(&error)),
    };
    match done {
        Ok(code) => Ok(code),
        Err(fault) => {
            fault.send(&socket)?;
            Err(io::ErrorKind::Other.into())
        }
    }
}

/// Takes over the open socket whose number the argument is. It may be called once for each.
fn take_socket(number: Option<&OsString>) -> io::Result<UnixStream> {
    let number = number.and_then(|number| number.to_str()?.parse().ok());
    kernel::take_open_file(number.ok_or(io::ErrorKind::InvalidInput)?).map(UnixStream::from)
}

/// Turns this process into the program, and returns why when that fails.
fn become_program(start: &Start, socket: &UnixStream) -> Message {
    let mut command = match command(start) {
        Ok(command) => command,
        Err(fault) => return fault,
    };
    let prepared = limit::set_soft(start.open_files).and_then(|()| Message::Becoming.send(socket));
    if let Err(error) = prepared {
        return Message::not_started(&error);
    }
    Message::not_started(&command.exec())
}

/// Moves this process to the start folder, and returns the command that starts the program from there.
/// The message says why there is none.
pub fn command(start: &Start) -> Result<Command, Message> {
    let program = start.program.as_ref().ok_or(Message::NotFound)?;
    let path = path_of(program, &start.search_path).ok_or(Message::NotFound)?;
    let folder = Path::new(OsStr::from_bytes(start.start_folder.as_bytes()));
    std::env::set_current_dir(folder).map_err(|error| Message::not_started(&error))?;
    let variables = start.environment.iter().map(|variable| variable.as_pair());
    let arguments = program.arguments.iter();
    let mut command = Command::new(path);
    command
        .arg0(OsStr::from_bytes(program.name.as_bytes()))
        .args(arguments.map(|argument| OsStr::from_bytes(argument.as_bytes())))
        .env_clear()
        .env("PATH", joined(&start.search_path))
        .envs(variables);
    Ok(command)
}

/// Returns where the program lies, full or seen from the start folder, or nothing when no folder has it.
fn path_of(program: &Program, search_path: &[FullPath]) -> Option<PathBuf> {
    let Some(path) = &program.path else {
        return find_program(search_path, program.name.as_bytes());
    };
    let path = PathBuf::from(OsString::from_vec(path.as_bytes().to_vec()));
    if path.as_os_str().as_bytes().contains(&b'/') {
        return Some(path);
    }
    // A bare name would be looked up in PATH.
    Some(Path::new(".").join(path))
}

/// Returns the first program with the name in the folders.
fn find_program(folders: &[FullPath], name: &[u8]) -> Option<PathBuf> {
    folders.iter().find_map(|folder| {
        let path = [folder.as_bytes(), b"/", name].concat();
        let path = PathBuf::from(OsString::from_vec(path));
        let is_program = path.is_file() && access(&path, Access::EXEC_OK).is_ok();
        is_program.then_some(path)
    })
}

/// Returns the folders as the variable `PATH` holds them.
fn joined(folders: &[FullPath]) -> OsString {
    let folders: Vec<&[u8]> = folders.iter().map(FullPath::as_bytes).collect();
    OsString::from_vec(folders.join(&b':'))
}
