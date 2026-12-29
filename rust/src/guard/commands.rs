//! Carries out the agent's own add or commit, with only the files that the guard can take.

use std::ffi::OsStr;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use super::judge::find_checkout;
use super::left_out::LeftOut;
use super::maker::Maker;
use super::request::Taken;
use super::rooms::{Asking, Done, MESSAGE_FILE, Noting, Report, Room, Run, Unanswered};
use super::selection::Selection;
use super::settings::{Purpose, Variables};
use super::waiting::{Ends, GRACE_AFTER_ASKING, MOST_PASSED_ON};
use super::your_settings::Reader;
use super::{failure, read_list};
use crate::shim::request::Request;

/// The file in a git folder that holds the changes that a merge set aside.
const AUTOSTASH: &str = "MERGE_AUTOSTASH";

/// The exit code of a command that did nothing, since all that it named was left out.
const EXIT_ALL_LEFT_OUT: u8 = 1;

/// The tent that asks for a command, and what the guard has to carry it out with.
pub struct Tent<'a> {
    /// The finished list of the tent, in its JSON form.
    pub list: &'a [u8],
    /// The path of the real git, inside and outside.
    pub git: &'a Path,
    /// The path of `bwrap`.
    pub bwrap: &'a Path,
    /// The path of the program that makes the git rooms.
    pub maker: &'a Path,
    /// The looked-up folder of the camp.
    pub camp_folder: &'a Path,
    /// The environment variables that the camp was started with, each with its name and value.
    pub variables: &'a [(Vec<u8>, Vec<u8>)],
    /// The longest that git may take to read the user's settings.
    pub settings_limit: Duration,
    /// The longest that one command may run before it is asked to end.
    pub command_limit: Duration,
    /// Tells the user what could not be cleared up.
    pub report: Report,
}

/// Runs git for the request in the name of the tent, and returns what git answered.
/// It judges the folder of the request first, and runs nothing for one that the tent may not change.
/// No other command may work in the same git folder meanwhile.
/// The words of a refusal hold the bytes of paths as they are, so it is not safe to print.
pub fn carry_out(tent: &Tent, request: &Taken, ends: &Ends) -> Result<Done, Vec<u8>> {
    let request = request.request();
    let folder = request.folder.as_bytes();
    let checkout = find_checkout(tent.list, folder)?;
    // Git would wait until the time limit for a file such as a pipe, and the answer would not name it.
    if let Err(mut words) = checkout.check_files() {
        words.extend_from_slice(b": someone must look at the git folder outside the tent");
        return Err(words);
    }
    let list = read_list(tent.list)?;
    let maker = Maker::of(tent.maker, &list, tent.camp_folder)?;
    let asking = Asking {
        list: tent.list,
        git: tent.git,
        bwrap: tent.bwrap,
        folder: Path::new(OsStr::from_bytes(folder)),
    };
    let noting = Noting {
        longest: tent.command_limit + GRACE_AFTER_ASKING,
        report: Arc::clone(&tent.report),
    };
    let mut room = Room::new(maker, &asking, checkout, noting)?;
    let yours = Reader {
        git: tent.git,
        home: Path::new(OsStr::from_bytes(list.home.as_bytes())),
        variables: tent.variables,
        limit: tent.settings_limit,
    };
    // The room for questions holds this file from the start, and only an answer from there tells whether it counts.
    let ignored = room.read_ignore_file(&yours);
    room.open_questions(ignored.as_ref().ok().and_then(Option::as_deref))?;
    room.take_settings(ends)?;
    if !room.sets_ignore_file() {
        room.ignored = ignored?;
    }
    room.take_covers(ends)?;
    if request.command == "commit" {
        room.commit(&yours, request, ends)
    } else {
        room.add(request, ends)
    }
}

impl Room {
    /// Makes the commit that the request asks for.
    fn commit(&mut self, yours: &Reader, request: &Request, ends: &Ends) -> Result<Done, Vec<u8>> {
        let autostash = self.checkout.git_folder.join(AUTOSTASH);
        match fs::symlink_metadata(&autostash) {
            Err(error) if error.kind() == ErrorKind::NotFound => {}
            Err(error) => return Err(failure("look at", &autostash, error)),
            // Git would start another program to bring the changes back, and lose them when it cannot.
            Ok(_) => {
                return Err(b"a merge with changes set aside is under way: \
                    someone must conclude it outside the tent"
                    .to_vec());
            }
        }
        let identity: Variables = self.identity(yours)?;
        let mut options = request.options.clone();
        let mut chosen = Selection::default();
        let mut paths: Vec<Vec<u8>> = Vec::new();
        let mut input = Vec::new();
        let mut purpose = Purpose::TheCommand;
        let is_all = request.has("--all");
        if request.contradicts_itself() {
            // Git says so itself, and the first path is enough for that.
            purpose = Purpose::Question;
            if let Some(path) = request.paths.first() {
                paths = vec![b"--".to_vec(), path.as_bytes().to_vec()];
            }
        } else if is_all && self.known.is_empty() {
            options.retain(|option| option != "--all");
        } else if is_all || !request.paths.is_empty() {
            chosen = match self.choose(request, ends) {
                Ok(chosen) => chosen,
                Err(unanswered) => return own_answer(unanswered),
            };
            if is_all {
                // Git takes no paths with --all, and so none that exclude.
                options.retain(|option| option != "--all");
                options.push("--include".into());
            }
            if !chosen.is_emptied {
                (input, paths) = on_input(&chosen.paths);
            } else if request.has("--include") {
                options.retain(|option| option != "--include");
            } else {
                return Ok(all_left_out(&chosen.left));
            }
        }
        let mut arguments = vec![b"commit".to_vec()];
        arguments.extend(options.into_iter().map(String::into_bytes));
        if request.message.is_some() {
            arguments.push([b"--file=".as_slice(), MESSAGE_FILE].concat());
        }
        arguments.extend(paths);
        let mut run = self.git(purpose, arguments);
        run.environment.extend(identity);
        run.input = input;
        run.message = request
            .message
            .as_ref()
            .map(|message| message.as_bytes().to_vec());
        let mut done = self.run_own(request, run, &chosen.left, ends)?;
        if done.code == 0 && chosen.is_emptied && request.has("--dry-run") {
            done.code = EXIT_ALL_LEFT_OUT;
        }
        Ok(done)
    }

    /// Adds the files that the request asks for.
    fn add(&mut self, request: &Request, ends: &Ends) -> Result<Done, Vec<u8>> {
        let mut arguments = vec![b"add".to_vec()];
        arguments.extend(request.options.iter().map(|option| option.clone().into()));
        if request.paths.is_empty() && !request.has("--all") {
            if !request.has("--update") {
                // Git says itself that nothing was named.
                let run = self.git(Purpose::TheCommand, arguments);
                return self.run_own(request, run, &LeftOut::default(), ends);
            }
            if self.known.is_empty() {
                return Ok(Done::default());
            }
        }
        let chosen = match self.choose(request, ends) {
            Ok(chosen) => chosen,
            Err(unanswered) => return own_answer(unanswered),
        };
        if chosen.is_emptied {
            return Ok(all_left_out(&chosen.left));
        }
        let (input, options) = on_input(&chosen.paths);
        arguments.extend(options);
        let mut run = self.git(Purpose::TheCommand, arguments);
        run.input = input;
        self.run_own(request, run, &chosen.left, ends)
    }

    /// Runs the agent's own command. It adds to what git wrote which hooks were skipped, the files left out,
    /// and whether a commit was made after all.
    fn run_own(
        &mut self,
        request: &Request,
        mut run: Run,
        left: &LeftOut,
        ends: &Ends,
    ) -> Result<Done, Vec<u8>> {
        run.most = MOST_PASSED_ON;
        let is_commit = run.changes && request.command == "commit" && !request.has("--dry-run");
        let hooked = if run.changes {
            self.hooked_events(request, ends)?
        } else {
            Vec::new()
        };
        let before = if is_commit {
            self.head(ends)?
        } else {
            Vec::new()
        };
        let index = self.index_file();
        let mut done = self.run(&run, ends)?;
        done.errors = self.without_closed_folders(&done.errors);
        let message = request.message.as_ref().map(|message| message.as_bytes());
        if is_commit
            && done.code != 0
            && self.has_committed(&before, message.unwrap_or_default(), ends)
        {
            let words = format!(
                "tenter: the commit was made, though git ended with {}\n",
                done.code
            );
            done.errors.extend_from_slice(words.as_bytes());
            done.code = 0;
        }
        done.errors.extend(left.text());
        let has_new_index = self.has_new_index(index);
        done.errors.extend(super::hooks::skipped_hooks(
            hooked,
            request,
            done.code,
            has_new_index,
        ));
        Ok(done)
    }
}

/// Returns the input that gives git the paths, and the options that make it read them.
fn on_input(paths: &[Vec<u8>]) -> (Vec<u8>, Vec<Vec<u8>>) {
    let mut input = paths.join(&0);
    input.push(0);
    let options = ["--pathspec-from-file=-", "--pathspec-file-nul"];
    (input, options.map(|option| option.into()).into())
}

/// Returns the answer to a command of which all that was named is left out.
fn all_left_out(left: &LeftOut) -> Done {
    Done {
        errors: left.text(),
        code: EXIT_ALL_LEFT_OUT,
        ..Done::default()
    }
}

/// Returns what git said when it could not answer the guard: the agent's own command would fail the same way.
/// Any other failure comes back as it is.
fn own_answer(unanswered: Unanswered) -> Result<Done, Vec<u8>> {
    match unanswered {
        Unanswered::Git { code, mut said } => {
            said.push(b'\n');
            Ok(Done {
                errors: said,
                code,
                ..Done::default()
            })
        }
        other => Err(other.into()),
    }
}
