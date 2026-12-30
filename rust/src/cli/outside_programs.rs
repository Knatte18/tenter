//! Checks the programs of the commands that a list lets an agent have run outside.

use std::os::unix::ffi::OsStrExt;

use super::output::{readable, warn};
use crate::decide::Refused;
use crate::decide::renewal::{Unfit, Writer, check_program};
use crate::finished::{Agreement, List, OutsideCommand};
use crate::list::Text;
use crate::refusal::Refusal;

/// Gives each command of the list the program that it was settled with, wherever `PATH` leads now.
/// A command that is not settled as it is written keeps the one it has.
pub fn take_settled_programs(list: &mut List, settled: &Agreement) {
    for command in &mut list.outside {
        let mut commands = settled.outside.iter();
        if let Some(same) = commands.find(|one| one.has_line_of(command)) {
            command.program.clone_from(&same.program);
        }
    }
}

/// Refuses a list with a command whose program an agent of one of the writers could replace.
/// It warns about one whose program cannot be started, since every call is then refused.
pub fn check_outside_programs(list: &List, writers: &[Writer]) -> Result<(), Refusal> {
    for command in &list.outside {
        match check(command, writers) {
            Ok(()) => {}
            Err(Unfit::Replaceable { decider, reason }) => {
                let refused = match decider {
                    Some(decider) => decider.refuse(reason).into(),
                    None => Refused::without_line(&reason),
                };
                return Err(Refusal::new(readable(&refused.words())));
            }
            Err(Unfit::Unstartable(reason)) => {
                let words: [&[u8]; 6] = [
                    b"the command ",
                    command.name.as_bytes(),
                    b" in ",
                    command.file.as_bytes(),
                    b" cannot be run outside: ",
                    &reason,
                ];
                warn(&words.concat());
            }
        }
    }
    Ok(())
}

/// Says why the program of the command cannot be used, when it cannot.
fn check(command: &OutsideCommand, writers: &[Writer]) -> Result<(), Unfit> {
    let Some(program) = &command.program else {
        let reason = b" was not a program on this machine when tenter up looked for it";
        let reason = [command.words[0].as_bytes(), reason].concat();
        return Err(Unfit::Unstartable(reason));
    };
    let path = program.as_path().as_os_str().as_bytes().to_vec();
    let path = Text::new(path).expect("a full path holds no zero byte");
    check_program(&path, b"", writers, "answer a call").map(|_| ())
}
