//! Carries out the agent's own command. An add or a commit gets only the files that the doorman can take.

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
use super::reach::TentPlaces;
use super::read_list;
use super::request::Taken;
use super::rooms::{
    Asking, Changes, Done, GRACE_AFTER_ASKING, MESSAGE_FILE, Noting, PATHS_FILE, Report, Room, Run,
    Stores, Unanswered,
};
use super::selection::Selection;
use super::settings::Purpose;
use super::your_settings::Reader;
use crate::doors::door::doorway::Variables;
use crate::doors::door::waiting::Ends;
use crate::doors::git_door::table::{Command, Work, joined};
use crate::escape;
use crate::faults::failure;
use crate::finished::List;

/// The most bytes that the agent gets of each output.
pub const MOST_PASSED_ON: usize = 1 << 20;

/// The file in a git folder that holds the changes that a merge set aside.
const AUTOSTASH: &str = "MERGE_AUTOSTASH";

/// The exit code of a command that did nothing, since all that it named was left out.
const EXIT_ALL_LEFT_OUT: u8 = 1;

/// The tent that asks for a command, and what the doorman has to carry it out with.
pub struct Tent<'a> {
    /// The finished list of the tent, in its JSON form.
    pub list: &'a [u8],
    /// The places of every other running tent of the camp.
    pub others: &'a [TentPlaces],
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
/// It judges the folder and the command of the request first, and runs nothing where the tent may not change anything,
/// and no command that the list of the tent does not let in.
/// No other command may work in the same git folder meanwhile.
/// The words of a refusal hold the bytes of paths as they are, so it is not safe to print.
pub fn carry_out(tent: &Tent, taken: &Taken, ends: &Ends) -> Result<Done, Vec<u8>> {
    let folder = taken.request().folder.as_bytes();
    let checkout = find_checkout(tent.list, folder)?;
    // Git would wait until the time limit for a file such as a pipe, and the answer would not name it.
    if let Err(mut words) = checkout.check_files() {
        words.extend_from_slice(b": someone must look at the git folder outside the tent");
        return Err(words);
    }
    let list = read_list(tent.list)?;
    check_let_in(&list, taken.command())?;
    let maker = Maker::of(tent.maker, &list, tent.camp_folder)?;
    let paths = &taken.request().paths;
    let paths: Vec<&[u8]> = paths.iter().map(|path| path.as_bytes()).collect();
    let asking = Asking {
        list: tent.list,
        git: tent.git,
        bwrap: tent.bwrap,
        folder: Path::new(OsStr::from_bytes(folder)),
        paths: &paths,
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
    let done = room.do_command(&yours, taken, tent.others, ends);
    room.name_closed_lenders(done)
}

/// Refuses a command that the list of the tent does not let in.
fn check_let_in(list: &List, command: &Command) -> Result<(), Vec<u8>> {
    let words: Vec<&[u8]> = list.git_commands.iter().map(|one| one.as_bytes()).collect();
    if command.is_let_in_by(&words) {
        return Ok(());
    }
    Err(format!(
        "this tent does not have git {}: someone outside must add {} to the line git of the policy \
         and start a new tent",
        command.name,
        joined(command.words, "or")
    )
    .into_bytes())
}

impl Room {
    /// Opens the room for questions, learns from it what the command needs to know, and does the command.
    fn do_command(
        &mut self,
        yours: &Reader,
        taken: &Taken,
        others: &[TentPlaces],
        ends: &Ends,
    ) -> Result<Done, Vec<u8>> {
        if taken.command().work == Work::Push {
            self.open_questions(None)?;
            self.take_settings(ends)?;
            return self.push(yours, taken, ends);
        }
        // The room for questions holds this file from the start,
        // and only an answer from there tells whether it counts.
        let ignored = self.read_ignore_file(yours);
        self.open_questions(ignored.as_ref().ok().and_then(Option::as_deref))?;
        self.take_settings(ends)?;
        if !self.sets_ignore_file() {
            self.ignored = ignored?;
        }
        // Without an answer, each filter that a file asks for counts as described.
        self.filters_outside = yours.filters(self.folder.as_path()).ok();
        self.take_covers(ends)?;
        match taken.command().work {
            Work::Add => {
                let done = self.add(taken, ends);
                self.name_unused_attributes(done)
            }
            Work::Commit => {
                let done = self.commit(yours, taken, ends);
                self.name_unused_attributes(done)
            }
            Work::Remove
            | Work::Move
            | Work::Restore
            | Work::Unstage
            | Work::CheckOut
            | Work::Clean => self.change_files(taken, others, ends),
            Work::Reset
            | Work::GoTo
            | Work::Branch
            | Work::Tag
            | Work::Pick
            | Work::Revert
            | Work::Merge => self.change_history(yours, taken, others, ends),
            Work::Push => unreachable!("a push is done before the files are looked at"),
        }
    }

    /// Returns what came of a command, and adds to what git wrote that the attributes file
    /// which the repository names is not used, when the asking tent does not open it.
    fn name_unused_attributes(&self, done: Result<Done, Vec<u8>>) -> Result<Done, Vec<u8>> {
        done.map(|mut done| {
            done.errors.extend(self.unused_attributes_line());
            done
        })
    }

    /// Returns what came of a command. When that failed, it also says
    /// which lenders of the repository the asking tent does not open.
    fn name_closed_lenders(&self, done: Result<Done, Vec<u8>>) -> Result<Done, Vec<u8>> {
        if done.as_ref().is_ok_and(|done| done.code == 0) {
            return done;
        }
        let closed = self.checkout.closed_lenders_seen_in(&self.list);
        match done {
            Ok(mut done) => {
                for text in closed {
                    let line = format!("tenter: {}\n", escape::text(&text));
                    done.errors.extend_from_slice(line.as_bytes());
                }
                Ok(done)
            }
            Err(words) => Err([vec![words], closed].concat().join(&b". "[..])),
        }
    }

    /// Refuses a command that ends a merge when that merge has set changes aside.
    pub(super) fn refuse_set_aside_changes(&self) -> Result<(), Vec<u8>> {
        let autostash = self.checkout.git_folder.join(AUTOSTASH);
        match fs::symlink_metadata(&autostash) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(()),
            Err(error) => Err(failure("look at", &autostash, error)),
            // Git would start another program to bring the changes back, and lose them when it cannot.
            Ok(_) => Err(b"a merge with changes set aside is under way: \
                someone must conclude it outside the tent"
                .to_vec()),
        }
    }

    /// Makes the commit that the request asks for.
    fn commit(&mut self, yours: &Reader, taken: &Taken, ends: &Ends) -> Result<Done, Vec<u8>> {
        let request = taken.request();
        self.refuse_set_aside_changes()?;
        let identity: Variables = self.identity(yours)?;
        let mut options = request.options.clone();
        let mut chosen = Selection::default();
        let mut paths: Vec<Vec<u8>> = Vec::new();
        let mut paths_file = None;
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
                let (content, from_file) = paths_from(PATHS_FILE, &chosen.paths);
                paths_file = Some(content);
                paths = from_file;
            } else if request.has("--include") {
                options.retain(|option| option != "--include");
            } else {
                return Ok(all_left_out(&chosen.left));
            }
        }
        let mut arguments = vec![b"commit".to_vec()];
        arguments.extend(options.into_iter().map(String::into_bytes));
        let stores = if purpose == Purpose::Question || request.has("--dry-run") {
            Stores::Nothing
        } else {
            Stores::Commit
        };
        if request.message.is_some() {
            let file = match stores {
                Stores::Commit => b"-",
                _ => MESSAGE_FILE,
            };
            arguments.push([b"--file=", file].concat());
        }
        arguments.extend(paths);
        let mut run = self.git(purpose, arguments);
        run.environment.extend(identity);
        run.stores = stores;
        run.paths = paths_file;
        run.message = request
            .message
            .as_ref()
            .map(|message| message.as_bytes().to_vec());
        let mut done = self.run_own(taken, run, &chosen.left, ends)?;
        if done.code == 0 && chosen.is_emptied && request.has("--dry-run") {
            done.code = EXIT_ALL_LEFT_OUT;
        }
        Ok(done)
    }

    /// Adds the files that the request asks for.
    fn add(&mut self, taken: &Taken, ends: &Ends) -> Result<Done, Vec<u8>> {
        let request = taken.request();
        let mut arguments = vec![b"add".to_vec()];
        arguments.extend(request.options.iter().map(|option| option.clone().into()));
        if request.paths.is_empty() && !request.has("--all") {
            if !request.has("--update") {
                // Git says itself that nothing was named.
                let run = self.git(Purpose::TheCommand, arguments);
                return self.run_own(taken, run, &LeftOut::default(), ends);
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
        run.stores = Stores::Index;
        run.input = input;
        self.run_own(taken, run, &chosen.left, ends)
    }

    /// Runs the agent's own command. It adds to what git wrote which hooks were skipped, the files left out,
    /// and whether a commit was made after all.
    pub(super) fn run_own(
        &mut self,
        taken: &Taken,
        mut run: Run,
        left: &LeftOut,
        ends: &Ends,
    ) -> Result<Done, Vec<u8>> {
        run.most = MOST_PASSED_ON;
        let (request, command) = (taken.request(), taken.command());
        let changes = run.changes != Changes::Nothing;
        let is_commit = changes && command.work == Work::Commit && !request.has("--dry-run");
        let hooked = if changes {
            self.hooked_events(command, request, ends)?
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
pub(super) fn on_input(paths: &[Vec<u8>]) -> (Vec<u8>, Vec<Vec<u8>>) {
    paths_from(b"-", paths)
}

/// Returns the content of a file that gives git the paths, and the options that make it read them from there.
fn paths_from(file: &[u8], paths: &[Vec<u8>]) -> (Vec<u8>, Vec<Vec<u8>>) {
    let mut content = paths.join(&0);
    content.push(0);
    let from_file = [b"--pathspec-from-file=", file].concat();
    (content, vec![from_file, b"--pathspec-file-nul".to_vec()])
}

/// Returns the answer to a command of which all that was named is left out.
fn all_left_out(left: &LeftOut) -> Done {
    Done {
        errors: left.text(),
        code: EXIT_ALL_LEFT_OUT,
        ..Done::default()
    }
}

/// Returns what git said when it could not answer the doorman: the agent's own command would fail the same way.
/// Any other failure comes back as it is.
pub(super) fn own_answer(unanswered: Unanswered) -> Result<Done, Vec<u8>> {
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
