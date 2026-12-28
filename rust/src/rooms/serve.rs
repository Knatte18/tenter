//! What the first program does in a tent that takes orders: it runs one program after the other.

use std::ffi::OsStr;
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixStream;
use std::os::unix::process::CommandExt;
use std::process::{Child, Command};
use std::sync::Arc;

use rustix::io::Errno;
use seccompiler::sock_filter;

use super::alone::{Alone, steps_of};
use super::orders::{Answer, Order, OrderFiles, receive};
use crate::first::Message;
use crate::list::Bytes;
use crate::{kernel, limit, tent};

/// Tells the maker of the tent that orders are taken, and carries out each that comes, until no more can come.
/// Each program runs alone under the filter, with the soft limit on open files given.
/// It returns the exit code of this process, which is 0 unless something came that is no order.
/// This process must have only one thread. The message says why no order was taken.
pub fn run(
    filter: &Bytes,
    open_files: Option<u64>,
    orders: &UnixStream,
    maker: &UnixStream,
) -> Result<u8, Message> {
    let failed = |error: io::Error| Message::not_started(&error);
    let steps = steps_of(filter).ok_or_else(|| failed(Errno::INVAL.into()))?;
    limit::set_soft(open_files).map_err(failed)?;
    Message::Started.send(maker).map_err(failed)?;
    Ok(u8::from(serve(&steps.into(), orders).is_err()))
}

/// Carries out each order that comes, and answers it. An error means that no more can be taken.
fn serve(steps: &Arc<[sock_filter]>, orders: &UnixStream) -> io::Result<()> {
    while let Some((order, files)) = receive(orders)? {
        let answer = match start(&order, files, steps) {
            Ok(mut program) => Answer::ended(tent::code_of(program.wait()?)),
            Err(error) => Answer::not_started(&error),
        };
        answer.send(orders)?;
    }
    Ok(())
}

/// Starts the program of the order. This process holds none of the files when it returns.
fn start(order: &Order, files: OrderFiles, steps: &Arc<[sock_filter]>) -> io::Result<Child> {
    let mut arguments = order
        .arguments
        .iter()
        .map(|argument| OsStr::from_bytes(argument.as_bytes()));
    let name = arguments.next().ok_or(ErrorKind::InvalidInput)?;
    let [input, output, errors] = files;
    let mut command = Command::new(OsStr::from_bytes(order.path.as_bytes()));
    command
        .arg0(name)
        .args(arguments)
        .env_clear()
        .envs(order.environment.iter().map(|variable| variable.as_pair()))
        .current_dir(OsStr::from_bytes(order.folder.as_bytes()))
        .stdin(input)
        .stdout(output)
        .stderr(errors);
    let mut locks = Alone::ready(Arc::clone(steps))?;
    // The first program must stay able to start the next one, so only the new process gets the locks.
    kernel::start_prepared(command, move || locks.set())
}
