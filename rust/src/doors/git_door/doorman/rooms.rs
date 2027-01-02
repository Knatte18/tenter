//! Decides what the git rooms hold, the small tents that git runs in for one command:
//! the asking tent's list without its programs and without the other checkouts, and the git folder.
//! The git that does the command can write in the git folder, in the project's files, or in both.
//! When it can write in the files, no path that an agent can know leads to a git folder that it can write in.
//! It also runs git in the room for the command, and notes it meanwhile.

use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::fs;
use std::io;
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{Duration, Instant};

use rustix::event::PollFlags;
use rustix::fs::{CWD, FileType, fstat};
use rustix::io::Errno;
use rustix::process::{getgid, getuid};

use super::attributes::take_attributes;
use super::branches::OwnBranches;
use super::index::OwnIndex;
use super::judge::NEW_TENT_ADVICE;
use super::links::StoredLink;
use super::maker::{Folder, Maker, could_not_run, how_it_went, random_name};
use super::notes::{Broken, Noted};
use super::pathspecs::read_pathspec;
use super::questions::Questions;
use super::read_list;
use super::settings::Own;
use crate::doors::door::waiting::{Ends, Input, Output, Running, wait};
use crate::faults::failure;
use crate::filter::Made;
use crate::finished::{Kind, List, Place};
use crate::list::{
    ForRoom, FullPath, Moved, Program, RoomPlaces, Text, User, Variable, is_covered,
};
use crate::look_up::{Found, as_path, clean, join, look_up, name_of, parent};
use crate::repositories::{Checkout, checkouts};
use crate::rooms::Order;
use crate::tent::open::without_links;

/// Where the message of a commit or tag lies in the room for the command.
pub(super) const MESSAGE_FILE: &[u8] = b"/run/tenter/message";

/// Where the paths of a commit lie in the room for the command.
pub(super) const PATHS_FILE: &[u8] = b"/run/tenter/paths";

/// How many empty lines stand before a message that git reads from its input. Git leaves them out of the commit.
/// They are more than the pipes on the way hold, so git has begun to read once all are written,
/// and it stores the files of the commit before it reads.
const LINES_BEFORE_MESSAGE: usize = 1 << 20;

/// Where the user's own ignore file lies in a room.
pub(super) const IGNORE_FILE: &[u8] = crate::list::IGNORE_FILE.as_bytes();

/// The most bytes of an answer that the doorman itself reads.
pub(super) const MOST_ANSWERED: usize = 32 << 20;

/// How long a git that may write has to end by itself after it was asked to.
pub(super) const GRACE_AFTER_ASKING: Duration = Duration::from_secs(2);

/// The name that git is started by.
const GIT_NAME: &[u8] = b"git";

/// The name that the user has in both rooms.
const ROOM_USER: &[u8] = b"tenter";

/// Tells the user what could not be cleared up, in words that are not safe to print.
pub type Report = Arc<dyn Fn(&[u8]) + Send + Sync>;

/// What is known about the one who asks for a command.
pub struct Asking<'a> {
    /// The finished list of the tent, in its JSON form.
    pub list: &'a [u8],
    /// The path of the real git, inside and outside.
    pub git: &'a Path,
    /// The path of `bwrap`.
    pub bwrap: &'a Path,
    /// The looked-up path of the working folder.
    pub folder: &'a Path,
    /// The paths that the command names, each as the agent wrote it.
    pub paths: &'a [&'a [u8]],
}

/// How a command that may write is noted.
pub struct Noting {
    /// The most time that a command has from its note until it is killed.
    pub longest: Duration,
    pub report: Report,
}

/// What a git may write in.
#[derive(Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum Changes {
    #[default]
    Nothing,
    GitFolder,
    /// The files of the checkout that the asking tent can write in, and an index of its own,
    /// which becomes that of the checkout afterwards.
    ProjectFiles,
    /// Those files, and the git folder at a path that no agent can guess.
    /// At its own path, that folder is only for reading.
    FilesAndGitFolder,
}

/// Where a git stores files of the project, so that the links among them are judged before that counts.
/// A git that stores nothing there has no such place.
#[derive(Clone, Copy, PartialEq, Eq, Default)]
pub enum Stores {
    #[default]
    Nothing,
    /// In the index. Git gets a copy of it to write in.
    Index,
    /// In a commit. Git gets its message on its input, and only once the links are judged.
    Commit,
}

/// A branch that git reads by its name, and the commit that the doorman judged it by.
#[derive(Clone)]
pub struct Judged {
    /// The full name, which begins with `refs/heads/`.
    pub name: Vec<u8>,
    /// The full name of the commit.
    pub id: String,
}

/// One git to run.
#[derive(Default)]
pub struct Run {
    /// The arguments without the name of git.
    pub arguments: Vec<Vec<u8>>,
    /// Where git starts. Without it, that is the working folder.
    pub folder: Option<PathBuf>,
    pub input: Vec<u8>,
    /// Is put in the room for the command as a file, but for a git that stores a commit, which reads it as its input.
    /// It counts only for a git that changes something.
    pub message: Option<Vec<u8>>,
    /// Is put in the room for the command as a file with paths, each of which ends with a zero byte.
    pub paths: Option<Vec<u8>>,
    /// Every variable of git, each with its name and value.
    pub environment: Vec<(Vec<u8>, Vec<u8>)>,
    pub changes: Changes,
    pub stores: Stores,
    /// The full names of the branches and tags that git makes, beside what it does with the checked-out branch.
    pub new_names: Vec<Vec<u8>>,
    /// Names the judged commit for this git, whatever another git makes of the branch meanwhile.
    /// Only a git that can write in the project's files and the git folder can have it, and it may make no branch.
    pub judged: Option<Judged>,
    /// The most bytes that are kept of each output.
    pub most: usize,
}

/// Why git gave the doorman no answer.
pub(super) enum Unanswered {
    /// Git ended with a code that the question does not have, and said this.
    Git { code: u8, said: Vec<u8> },
    /// Anything else, in words that are not safe to print.
    Other(Vec<u8>),
}

impl From<Vec<u8>> for Unanswered {
    fn from(words: Vec<u8>) -> Self {
        Self::Other(words)
    }
}

impl From<Unanswered> for Vec<u8> {
    fn from(unanswered: Unanswered) -> Self {
        match unanswered {
            Unanswered::Git { code, said } => {
                let start =
                    format!("git ended with {code} when the git doorman asked about the command: ");
                [start.as_bytes(), &said].concat()
            }
            Unanswered::Other(words) => words,
        }
    }
}

/// What came of one git.
#[derive(Debug, Default)]
pub struct Done {
    pub output: Vec<u8>,
    pub errors: Vec<u8>,
    /// That of git, or 128 and the number of the signal that ended it.
    pub code: u8,
    /// Whether `output` or `errors` is not all that git wrote.
    pub is_cut: bool,
}

/// What the rooms for one command have in common. Its parts are ended and removed when it is dropped.
/// It stays on one thread.
pub struct Room {
    pub(super) maker: Maker,
    noting: Noting,
    bwrap: FullPath,
    /// The looked-up path of git.
    git: FullPath,
    /// The finished list of the asking tent.
    pub(super) list: Arc<List>,
    pub(super) checkout: Checkout,
    /// The looked-up path of the working folder.
    pub(super) folder: FullPath,
    /// Those of the asking tent, without its programs, the other checkouts and anything open for writing.
    pub(super) places: Vec<Place>,
    /// Hide the other repositories in the checkout from the git that does the command. None lies in another.
    pub covers: Vec<Place>,
    /// The files that git knows, sorted and as seen from the top folder.
    pub(super) known: Vec<Vec<u8>>,
    /// Those of them that are submodules, by their full paths.
    pub(super) submodules: Vec<Vec<u8>>,
    /// Those of the known files that are links, as the index has them.
    pub(super) links: BTreeSet<StoredLink>,
    /// What the `info/attributes` of the repository holds in the room for the command.
    attributes: Vec<u8>,
    /// The content of the user's own ignore file, when it counts.
    pub(super) ignored: Option<Vec<u8>>,
    /// What the repository itself sets.
    pub(super) own: Own,
    /// The names of the filters that are described outside the repository, when that is known.
    pub(super) filters_outside: Option<BTreeSet<Vec<u8>>>,
    /// The path in a room that the git folder lies below when git can write in the project's files too.
    unguessable: Vec<u8>,
    /// The room that every git which changes nothing runs in.
    questions: Option<Questions>,
    /// The content of the ignore file that the room for questions has.
    ignored_in_questions: Option<Vec<u8>>,
}

impl Room {
    /// Returns what the rooms for a command in the checkout have in common. The checkout must have files.
    /// It makes the `info/attributes` of its repository when there is none.
    /// It refuses a closed place of the asking tent that can no longer be closed.
    /// The words of a refusal hold the bytes of paths as they are, so it is not safe to print.
    pub fn new(
        maker: Maker,
        asking: &Asking,
        checkout: Checkout,
        noting: Noting,
    ) -> Result<Self, Vec<u8>> {
        let list = read_list(asking.list)?;
        let git = look_up(asking.git).map_err(|error| failure("look up", asking.git, error))?;
        let top = checkout
            .folder
            .as_deref()
            .expect("a command works in a checkout that has files");
        let kept = without_programs(&list, &git.path, top.as_os_str().as_bytes());
        let kept = without_other_checkouts(kept, &list, &checkout, &git.path, asking.paths);
        let places = only_for_reading(kept)?;
        let attributes = take_attributes(&checkout.common_folder)?;
        let name = random_name().map_err(|error| could_not_run(error.to_string().as_bytes()))?;
        Ok(Self {
            maker,
            noting,
            bwrap: full(asking.bwrap.as_os_str().as_bytes()),
            git: full(&git.path),
            list: Arc::new(list),
            folder: full(asking.folder.as_os_str().as_bytes()),
            places,
            covers: Vec::new(),
            known: Vec::new(),
            submodules: Vec::new(),
            links: BTreeSet::new(),
            attributes,
            ignored: None,
            own: Own::default(),
            filters_outside: None,
            unguessable: format!("/run/tenter/{name}").into_bytes(),
            questions: None,
            ignored_in_questions: None,
            checkout,
        })
    }

    /// Begins to make the room for questions, with `ignored` as the user's ignore file.
    /// It does not wait until the room is made: the first question does.
    pub fn open_questions(&mut self, ignored: Option<&[u8]>) -> Result<(), Vec<u8>> {
        self.ignored_in_questions = ignored.map(<[u8]>::to_vec);
        self.make_room_for_questions()
    }

    /// Begins to make the room for questions, in the place of one that was opened before.
    fn make_room_for_questions(&mut self) -> Result<(), Vec<u8>> {
        let mut places = self.with_git_folders(self.places.to_vec(), Kind::Read);
        if let Some(content) = &self.ignored_in_questions {
            put(&mut places, put_in(IGNORE_FILE.to_vec(), content));
        }
        // Each order names a folder of its own.
        let holds = RoomPlaces {
            places,
            ..RoomPlaces::default()
        };
        let list = self.list_with(Made::RoomForQuestions, holds, full(b"/"));
        let report = Arc::clone(&self.noting.report);
        self.questions = Some(Questions::open(&self.maker, list, report)?);
        Ok(())
    }

    /// Runs git in the room for questions, which must be open then, or in a room of its own when it changes something.
    /// When one of the ends comes, a git that changes nothing is killed with its room once that is made,
    /// and any other git, and a room that is not made yet, is asked to end and killed two seconds later.
    /// While git was never started, the room is made once more when `bwrap` could not make it,
    /// and each time that a place of it has gone away meanwhile.
    pub fn run(&mut self, run: &Run, ends: &Ends) -> Result<Done, Vec<u8>> {
        let is_question = run.changes == Changes::Nothing;
        let mut may_repeat = true;
        loop {
            let done = if is_question {
                self.run_in_questions(run, ends)
            } else {
                self.run_the_command(run, ends)
            };
            let broken = match done {
                Ok(done) => return Ok(done),
                Err(broken) => broken,
            };
            if matches!(broken, Broken::AfterStart(_)) {
                return Err(broken.into());
            }
            let has_lost_place = self.leave_out_gone_places()?;
            let is_repeated = matches!(broken, Broken::NoRoom(_)) && may_repeat;
            if !has_lost_place && !is_repeated {
                return Err(broken.into());
            }
            may_repeat &= !is_repeated;
            if is_question {
                self.make_room_for_questions()?;
            }
        }
    }

    /// Leaves out the places and covers that are no longer there, and reports whether there was one.
    /// It refuses a closed place that can no longer be closed.
    fn leave_out_gone_places(&mut self) -> Result<bool, Vec<u8>> {
        let before = self.places.len() + self.covers.len();
        self.places = only_for_reading(std::mem::take(&mut self.places))?;
        for cover in std::mem::take(&mut self.covers) {
            if is_still_there(&cover)? {
                self.covers.push(cover);
            }
        }
        Ok(self.places.len() + self.covers.len() < before)
    }

    /// Runs git in the room for questions, which must be open.
    fn run_in_questions(&mut self, run: &Run, ends: &Ends) -> Result<Done, Broken> {
        let order = Order {
            path: self.git.clone(),
            arguments: [GIT_NAME]
                .into_iter()
                .chain(run.arguments.iter().map(Vec::as_slice))
                .map(text)
                .collect(),
            environment: variables(&run.environment),
            folder: self.start_folder(run),
        };
        let questions = self
            .questions
            .as_mut()
            .expect("the room for questions is opened before a question");
        questions.run(&order, &run.input, run.most, ends)
    }

    /// Runs a git that changes nothing, and returns what it wrote.
    /// It keeps the most that the doorman reads, whatever `run` says.
    /// An exit code that is neither 0 nor in `accepted` is an error with what git said, and so is an answer that is cut.
    pub fn ask(&mut self, run: Run, accepted: &[u8], ends: &Ends) -> Result<Done, Vec<u8>> {
        Ok(self.question(run, accepted, ends)?)
    }

    /// Does what `ask` does, and tells apart a git that could not answer.
    pub(super) fn question(
        &mut self,
        mut run: Run,
        accepted: &[u8],
        ends: &Ends,
    ) -> Result<Done, Unanswered> {
        run.most = MOST_ANSWERED;
        let done = self.run(&run, ends)?;
        if done.is_cut {
            let words: &[u8] =
                b"the command or the repository is about more files than the git doorman can look \
                through: name fewer paths, or have the command run outside the tent";
            return Err(words.to_vec().into());
        }
        if done.code != 0 && !accepted.contains(&done.code) {
            return Err(Unanswered::Git {
                code: done.code,
                said: done.errors.trim_ascii().to_vec(),
            });
        }
        Ok(done)
    }

    /// Runs git in a room of its own, notes it meanwhile, and returns when that room is gone.
    /// It refuses what git would store when that holds a new link which leads out, and nothing is changed then.
    fn run_the_command(&mut self, run: &Run, ends: &Ends) -> Result<Done, Broken> {
        let mut refused = None;
        let folder = self.maker.new_folder()?;
        let noted = Noted::begin(
            self.maker.camp_folder(),
            &self.checkout,
            run.new_names.clone(),
            folder,
            &self.noting,
        )?;
        let done = noted.follow(|folder| {
            if let Some(judged) = &run.judged {
                let branches = self.take_branches(judged, folder, ends)?;
                let done = self.start(folder, run, None, Some(&branches), &mut refused, ends)?;
                branches.put_back().map_err(Broken::AfterStart)?;
                return Ok(done);
            }
            if run.changes != Changes::ProjectFiles && run.stores != Stores::Index {
                return self.start(folder, run, None, None, &mut refused, ends);
            }
            let mut index = OwnIndex::take(&self.checkout.git_folder, folder)?;
            let done = self.start(folder, run, Some(&index), None, &mut refused, ends)?;
            let filled = index.fill_lock().map_err(Broken::AfterStart)?;
            if let Some(lock) = filled.filter(|_| run.stores == Stores::Index) {
                refused = self.refuse_added_links(&lock, ends).err();
            }
            if refused.is_none() {
                index.put_back().map_err(Broken::AfterStart)?;
            }
            Ok(done)
        })?;
        refused.map_or(Ok(done), |words| Err(Broken::AfterStart(words)))
    }

    /// Returns a copy of the branches, in which the judged one names the commit that it was judged by.
    /// It refuses when the repository keeps them in tables and the branch has moved by now.
    fn take_branches(
        &mut self,
        judged: &Judged,
        folder: &Folder,
        ends: &Ends,
    ) -> Result<OwnBranches, Vec<u8>> {
        let mut branches = OwnBranches::take(&self.checkout.common_folder, folder, judged)?;
        if branches.is_locked() {
            if self.find_id(&judged.name, ends)?.as_ref() != Some(&judged.id) {
                let why: &[u8] = b" was moved while the command was judged: \
                    nothing was changed, so run the command again";
                return Err([&judged.name, why].concat());
            }
            // A worktree has tables of its own for what it has checked out, so git changes none of these.
            if self.checkout.git_folder != self.checkout.common_folder {
                branches.unlock();
            }
        }
        Ok(branches)
    }

    /// Runs git in the room for the command, which has the folder given,
    /// with the index and the branches when it gets those of its own.
    /// `refused` gets the reason when git is kept from making its commit.
    fn start(
        &mut self,
        folder: &Folder,
        run: &Run,
        index: Option<&OwnIndex>,
        branches: Option<&OwnBranches>,
        refused: &mut Option<Vec<u8>>,
        ends: &Ends,
    ) -> Result<Done, Broken> {
        let failed = |error: io::Error| could_not_run(error.to_string().as_bytes());
        let (their_input, to_git) = io::pipe().map_err(failed)?;
        let (from_git, their_output) = io::pipe().map_err(failed)?;
        let (errors_from_git, their_errors) = io::pipe().map_err(failed)?;
        let mut input = match &run.message {
            Some(message) if run.stores == Stores::Commit => {
                Input::held_after(to_git, vec![b'\n'; LINES_BEFORE_MESSAGE], message)
            }
            _ => Input::new(to_git, run.input.clone()),
        }
        .map_err(failed)?;
        let mut output = Output::new(from_git, run.most).map_err(failed)?;
        let mut errors = Output::new(errors_from_git, run.most).map_err(failed)?;
        let mut holds = self.places_for(run);
        let mut environment = variables(&run.environment);
        if let Some(index) = index {
            let bytes = index.folder().as_os_str().as_bytes();
            put(&mut holds.places, plain(bytes, Kind::Write));
            environment.push(Variable {
                name: text(b"GIT_INDEX_FILE"),
                value: text(index.path().as_os_str().as_bytes()),
            });
        }
        if let Some(branches) = branches {
            let inside = self.moved(branches.real().as_os_str().as_bytes());
            let inside = inside.expect("the branches lie in a git folder of the checkout");
            holds.moved.push(Moved {
                source: full(branches.folder().as_os_str().as_bytes()),
                path: full(&inside),
                can_be_changed: branches.is_locked(),
            });
        }
        let start_folder = self.start_folder(run);
        let mut list = self.list_with(Made::RoomForTheCommand, holds, start_folder);
        list.environment = environment;
        list.program = Some(Program {
            name: text(GIT_NAME),
            path: Some(text(self.git.as_bytes())),
            arguments: run.arguments.iter().map(|one| text(one)).collect(),
        });
        let stdio = [their_input.into(), their_output.into(), their_errors.into()];
        // An index that is there before git starts was left by another git, or planted.
        let left_over = match run.stores {
            Stores::Commit => self.next_indexes()?,
            Stores::Nothing | Stores::Index => BTreeSet::new(),
        };
        let mut program = self
            .maker
            .start(folder, list, Vec::<OwnedFd>::new(), stdio)?;
        let may_go_on = || {
            *refused = self.refuse_committed_links(&left_over, ends).err();
            refused.is_none()
        };
        let outputs = [&mut output, &mut errors];
        let status = follow(&mut program, &mut input, outputs, ends, may_go_on)
            .map_err(|error| Broken::AfterStart(failed(error)))?;
        if let Some(words) = folder.words_if_maker_was_killed(&program, status) {
            (self.noting.report)(&words);
        }
        let went = how_it_went(folder, &errors.kept, Some(status))?;
        Ok(Done {
            is_cut: output.is_cut || errors.is_cut || went.is_output_lost,
            output: self.with_real_paths(output.kept),
            errors: self.with_real_paths(errors.kept),
            code: went.code,
        })
    }

    /// Returns what the room for the git that does the command holds.
    fn places_for(&self, run: &Run) -> RoomPlaces {
        let mut places = self.places.to_vec();
        let mut git_folders = Kind::Write;
        if run.changes != Changes::GitFolder {
            // A link that an agent has made in the project can lead to the git folder,
            // where git would then write a hook or a setting.
            git_folders = Kind::Read;
            self.open_project_files(&mut places);
        }
        places.retain(|place| {
            let path = place.path.as_bytes();
            !self.covers.iter().any(|cover| cover.path.covers(path))
        });
        places.extend_from_slice(&self.covers);
        let mut places = self.with_git_folders(places, git_folders);
        let common = self.checkout.common_folder.as_os_str().as_bytes();
        let attributes = join(&join(common, b"info"), b"attributes");
        put(&mut places, put_in(attributes, &self.attributes));
        if let Some(content) = &self.ignored {
            put(&mut places, put_in(IGNORE_FILE.to_vec(), content));
        }
        if let Some(content) = &run.message
            && run.stores != Stores::Commit
        {
            put(&mut places, put_in(MESSAGE_FILE.to_vec(), content));
        }
        if let Some(content) = &run.paths {
            put(&mut places, put_in(PATHS_FILE.to_vec(), content));
        }
        let mut holds = RoomPlaces {
            places,
            ..RoomPlaces::default()
        };
        if run.changes == Changes::FilesAndGitFolder {
            self.add_moved_git_folders(&mut holds);
        }
        holds
    }

    /// Adds the git folders of the checkout once more, open for writing at their unguessable paths.
    /// What decides otherwise about something in them decides the same there.
    fn add_moved_git_folders(&self, holds: &mut RoomPlaces) {
        let mut added = Vec::new();
        for place in &holds.places {
            let path = place.path.as_bytes();
            let Some(moved) = self.moved(path) else {
                continue;
            };
            match place.kind {
                Kind::Read | Kind::Write | Kind::Locked | Kind::Sockets => {
                    holds.moved.push(Moved {
                        source: place.path.clone(),
                        path: full(&moved),
                        can_be_changed: self.is_git_folder(path),
                    });
                }
                Kind::ClosedFolder
                | Kind::ClosedFile
                | Kind::Link
                | Kind::PutIn
                | Kind::EmptyFolder => added.push(Place {
                    path: full(&moved),
                    ..place.clone()
                }),
            }
        }
        holds.places.extend(added);
    }

    /// Reports whether the path is that of a git folder of the checkout.
    fn is_git_folder(&self, path: &[u8]) -> bool {
        let checkout = &self.checkout;
        [&checkout.git_folder, &checkout.common_folder]
            .into_iter()
            .any(|folder| folder.as_os_str().as_bytes() == path)
    }

    /// Returns the git folders of the checkout, each with the folder that it lies in at its unguessable path.
    /// One that lies in another is left out.
    fn moved_folders(&self) -> Vec<(&[u8], Vec<u8>)> {
        let common = self.checkout.common_folder.as_os_str().as_bytes();
        let own = self.checkout.git_folder.as_os_str().as_bytes();
        let mut folders = vec![(common, self.unguessable.clone())];
        if !is_covered(own, common) {
            folders.push((own, [&self.unguessable, b"-own".as_slice()].concat()));
        }
        folders
    }

    /// Returns the unguessable path of what lies at the path, when that is in a git folder of the checkout.
    pub(super) fn moved(&self, path: &[u8]) -> Option<Vec<u8>> {
        let folders = self.moved_folders();
        let (folder, around) = folders
            .into_iter()
            .find(|(folder, _)| is_covered(path, folder))?;
        Some(
            [
                around.as_slice(),
                b"/",
                name_of(folder),
                &path[folder.len()..],
            ]
            .concat(),
        )
    }

    /// Returns what git wrote, with the paths outside in the place of the unguessable ones.
    fn with_real_paths(&self, mut written: Vec<u8>) -> Vec<u8> {
        // The path of the one begins with that of the other, so the longer goes first.
        for (folder, around) in self.moved_folders().into_iter().rev() {
            let outside = parent(folder);
            let outside = outside.strip_suffix(b"/").unwrap_or(outside);
            written = replaced(&written, &around, outside);
        }
        written
    }

    /// Opens for writing what the asking tent can write in of the checkout, and nothing outside it.
    fn open_project_files(&self, places: &mut Vec<Place>) {
        let top = self.top();
        for place in places.iter_mut() {
            let path = place.path.as_bytes();
            let mut listed = self.list.places.iter();
            if place.kind == Kind::Read
                && is_covered(path, top)
                && listed.any(|one| one.path.as_bytes() == path && one.kind == Kind::Write)
            {
                place.kind = Kind::Write;
            }
        }
        // The tent can write in the top folder, by a place there or around it.
        put(places, plain(top, Kind::Write));
    }

    /// Returns the places with the git folders of the checkout in them, open as `kind` says.
    /// What is closed in those folders stays closed.
    fn with_git_folders(&self, mut places: Vec<Place>, kind: Kind) -> Vec<Place> {
        let common = &self.checkout.common_folder;
        let common_bytes = common.as_os_str().as_bytes();
        for folder in checkouts(common) {
            let folder = folder.as_os_str().as_bytes();
            if !is_covered(folder, common_bytes) || folder == common_bytes {
                continue;
            }
            let around = nearest(&self.places, folder);
            if around
                .is_some_and(|place| place.path.as_bytes() != folder && place.kind.is_readable())
            {
                put(&mut places, plain(folder, Kind::Read));
            }
        }
        put(&mut places, plain(common_bytes, kind));
        let own = self.checkout.git_folder.as_os_str().as_bytes();
        if !is_covered(own, common_bytes) {
            put(&mut places, plain(own, kind));
        }
        places
    }

    /// Returns the list that a room of the kind is made from, but for what runs in it.
    fn list_with(&self, kind: Made, holds: RoomPlaces, start_folder: FullPath) -> ForRoom {
        ForRoom {
            kind,
            holds,
            environment: Vec::new(),
            start_folder,
            bwrap: self.bwrap.clone(),
            user: User {
                name: text(ROOM_USER),
                number: getuid().as_raw(),
                group: getgid().as_raw(),
                home: self.list.home.clone(),
            },
            program: None,
            orders: None,
        }
    }

    /// Returns the folder that git starts in.
    fn start_folder(&self, run: &Run) -> FullPath {
        match &run.folder {
            Some(folder) => full(folder.as_os_str().as_bytes()),
            None => self.folder.clone(),
        }
    }
}

/// Carries the input and the outputs of the program that makes the room for the command, until it has ended.
/// When one of the ends comes, the program is asked to end, and killed when it has not after a while.
/// `may_go_on` is asked once all but the input that is held back is written, and tells whether the program gets that too.
fn follow(
    program: &mut Running,
    input: &mut Input,
    [output, errors]: [&mut Output; 2],
    ends: &Ends,
    mut may_go_on: impl FnMut() -> bool,
) -> io::Result<std::process::ExitStatus> {
    let mut ends = *ends;
    // When the program is killed, and when what is left in its pipes is given up.
    let mut kill_at = None;
    let mut give_up_at: Option<Instant> = None;
    loop {
        let has_ended = give_up_at.is_some();
        if has_ended && output.is_done() && errors.is_done() {
            break;
        }
        if give_up_at.is_some_and(|at| Instant::now() >= at) {
            break;
        }
        if input.is_held() && !has_ended && kill_at.is_none() {
            if may_go_on() {
                input.go_on();
            } else {
                input.end();
            }
        }
        let wake = {
            let others: &[_] = if has_ended {
                &[]
            } else {
                &[(program.held(), PollFlags::IN)]
            };
            let outputs = &mut [&mut *output, &mut *errors];
            wait(
                Some(&mut *input),
                outputs,
                others,
                &ends,
                give_up_at.or(kill_at),
            )?
        };
        if wake.has_ended {
            program.ask_to_end();
            kill_at = Some(Instant::now() + GRACE_AFTER_ASKING);
            ends = Ends::default();
        }
        if kill_at.is_some_and(|at| Instant::now() >= at) {
            program.kill();
            kill_at = None;
        }
        if wake.ready.first() == Some(&true) {
            give_up_at = Some(Instant::now() + GRACE_AFTER_ASKING);
            kill_at = None;
            ends = Ends::default();
        }
    }
    program.wait()
}

/// Returns the places of the list without those of its listed programs, and without the links that lead to them.
/// It keeps the looked-up path `git`, what lies in the folder `top`, and what the policy opens by its path.
/// Everything that the list closes stays closed.
fn without_programs(list: &List, git: &[u8], top: &[u8]) -> Vec<Place> {
    let is_policy = |path: &[u8]| {
        let mut folders = list.policy_folders.iter();
        folders.any(|folder| folder.as_bytes() == path)
    };
    let programs: HashSet<Vec<u8>> = list
        .programs
        .iter()
        .filter_map(|program| look_up(program.path.as_path()).ok())
        .map(|found| found.path)
        .filter(|path| path != git && !is_policy(path))
        .collect();
    let mut places = list.places.to_vec();
    places.retain(|place| {
        let path = place.path.as_bytes();
        if is_covered(path, top) {
            return true;
        }
        match place.kind {
            Kind::Read => !programs.contains(path),
            Kind::Link => !look_up(as_path(path)).is_ok_and(|found| programs.contains(&found.path)),
            _ => true,
        }
    });
    places
}

/// Returns the places with every other checkout that has any of its own closed as one folder, or left out
/// where nothing around it is open. A folder that holds nothing but such checkouts can be closed as a whole,
/// unless one of `paths`, those that the command names, is a full one that does not lie in `checkout`.
/// What lies in `checkout` and in its git folders stays as it is.
/// So do the objects that another repository lends to it, where the tent can read them.
/// So does a checkout that holds the looked-up path `git`, and each one when the settings may name a file elsewhere.
fn without_other_checkouts(
    mut places: Vec<Place>,
    list: &List,
    checkout: &Checkout,
    git: &[u8],
    paths: &[&[u8]],
) -> Vec<Place> {
    if checkout.names_files_elsewhere() {
        return places;
    }
    let mut lenders = checkout.lenders();
    lenders.retain(|lender| list.can_read(lender));
    let top = checkout.folder.as_ref();
    let own: Vec<&[u8]> = [&checkout.git_folder, &checkout.common_folder]
        .into_iter()
        .chain(top)
        .map(|folder| folder.as_os_str().as_bytes())
        .collect();
    let is_own = |path: &[u8]| own.iter().any(|folder| is_covered(path, folder));
    let is_lent = |path: &[u8]| lenders.iter().any(|lender| is_covered(path, &lender.path));
    let mut closed = HashSet::new();
    let others = list.repositories.iter();
    for other in others.filter_map(|one| one.folder.as_ref()) {
        let other = other.as_bytes();
        let is_left_out = |place: &Place| {
            let path = place.path.as_bytes();
            is_covered(path, other) && !is_own(path) && !is_lent(path)
        };
        if is_own(other) || is_covered(git, other) || !places.iter().any(is_left_out) {
            continue;
        }
        places.retain(|place| !is_left_out(place));
        if nearest(&places, other).is_some_and(|around| around.kind.is_readable()) {
            places.push(plain(other, Kind::ClosedFolder));
            closed.insert(other);
        }
    }
    // Git looks up each step of a full path outside the checkout, and says something else where it cannot.
    if !top.is_some_and(|top| names_full_path_outside(paths, top)) {
        close_folders_of_checkouts(&mut places, &closed, checkout);
    }
    // The checkout can lie in one that is closed now. Its git folders get places of their own in every room.
    if let Some(top) = top.map(|top| top.as_os_str().as_bytes())
        && nearest(&places, top).is_none_or(|around| !around.kind.is_readable())
    {
        places.push(plain(top, Kind::Read));
    }
    open_lenders(&mut places, &lenders);
    places
}

/// Reports whether one of the paths, as git takes them on its command line, is a full one that does not lie
/// in the folder `top`.
fn names_full_path_outside(paths: &[&[u8]], top: &Path) -> bool {
    let mut specs = paths.iter().map(|path| read_pathspec(path));
    specs.any(|spec| spec.text.starts_with(b"/") && !clean(&spec.text).starts_with(top))
}

/// Puts one closed folder over each folder that holds two or more of the `closed` checkouts, and nothing else
/// but the top folder of `checkout`, in place of one over each of them.
/// Where git would then name another worktree of the repository in other words, all stays as it is.
fn close_folders_of_checkouts(
    places: &mut Vec<Place>,
    closed: &HashSet<&[u8]>,
    checkout: &Checkout,
) {
    let top = checkout.folder.as_deref();
    let mut counts: BTreeMap<&[u8], usize> = BTreeMap::new();
    for place in places.iter() {
        if let Some(checkout) = closed.get(place.path.as_bytes()) {
            *counts.entry(parent(checkout)).or_default() += 1;
        }
    }
    counts.retain(|_, count| *count > 1);
    for folder in counts.into_keys() {
        let is_expected =
            |path: &Path| top == Some(path) || closed.contains(path.as_os_str().as_bytes());
        let holds_nothing_else = fs::read_dir(as_path(folder)).is_ok_and(|mut entries| {
            entries.all(|entry| entry.is_ok_and(|entry| is_expected(&entry.path())))
        });
        // Git follows a relative path to a worktree step by step, and names no worktree when it may not pass a folder.
        // A closed folder can be passed only when something in it is open.
        let can_be_passed = top.and_then(Path::parent) == Some(as_path(folder));
        if holds_nothing_else && (can_be_passed || !checkout.has_relative_worktrees()) {
            places.retain(|place| {
                let path = place.path.as_bytes();
                path != folder && !(closed.contains(path) && parent(path) == folder)
            });
            places.push(plain(folder, Kind::ClosedFolder));
        }
    }
}

/// Opens the folders of the lenders for reading where the places do not, with the links that lead to them.
fn open_lenders(places: &mut Vec<Place>, lenders: &[Found]) {
    let is_shut = |places: &[Place], path: &[u8]| {
        nearest(places, path).is_none_or(|around| !around.kind.is_readable())
    };
    for lender in lenders {
        for link in &lender.links {
            let is_there = places
                .iter()
                .any(|place| place.path.as_bytes() == link.path);
            if !is_there && is_shut(places, &link.path) {
                places.push(Place {
                    target: Some(text(&link.target)),
                    ..plain(&link.path, Kind::Link)
                });
            }
        }
        if is_shut(places, &lender.path) {
            places.push(plain(&lender.path, Kind::Read));
        }
    }
}

/// Returns those of the places that are still there, with those open for writing open for reading.
/// No socket is open in them. A file that the tent has a copy of its own of is closed.
fn only_for_reading(places: Vec<Place>) -> Result<Vec<Place>, Vec<u8>> {
    let mut kept = Vec::new();
    for one in &places {
        let mut place = one.clone();
        match place.kind {
            Kind::Link => {
                kept.push(place);
                continue;
            }
            Kind::Write | Kind::Sockets => place.kind = Kind::Read,
            Kind::PutIn => {
                let around = nearest(&places, parent(place.path.as_bytes()));
                if !around.is_some_and(|around| around.kind.is_readable()) {
                    continue;
                }
                place.kind = Kind::ClosedFile;
                place.content = None;
            }
            _ => {}
        }
        if is_still_there(&place)? {
            kept.push(place);
        }
    }
    Ok(kept)
}

/// Reports whether a place can still be opened without following a link.
/// It refuses a closed place that has become a link or something of another kind.
/// What was closed may then lie elsewhere.
fn is_still_there(place: &Place) -> Result<bool, Vec<u8>> {
    let is_closed = matches!(place.kind, Kind::ClosedFolder | Kind::ClosedFile);
    let path = place.path.as_bytes();
    let file = match without_links(CWD, path) {
        Ok(file) => file,
        Err(Errno::NOENT | Errno::NOTDIR) => return Ok(false),
        Err(error) if is_closed => {
            let why = format!(
                " was closed when this tent started, and cannot be closed now ({}): {NEW_TENT_ADVICE}",
                io::Error::from(error)
            );
            return Err([path, why.as_bytes()].concat());
        }
        Err(_) => return Ok(false),
    };
    let about = fstat(&file)
        .map_err(|error| failure("look at", place.path.as_path(), io::Error::from(error)))?;
    let is_folder = FileType::from_raw_mode(about.st_mode) == FileType::Directory;
    if is_closed && is_folder != (place.kind == Kind::ClosedFolder) {
        let why = format!(
            " was closed when this tent started, and is now of another kind: {NEW_TENT_ADVICE}"
        );
        return Err([path, why.as_bytes()].concat());
    }
    Ok(true)
}

/// Returns the one of the places that decides for the path.
pub(super) fn nearest<'a>(places: &'a [Place], path: &[u8]) -> Option<&'a Place> {
    let around = places.iter().filter(|place| place.path.covers(path));
    around.max_by_key(|place| place.path.as_bytes().len())
}

/// Returns the text with `new` wherever `old`, which is not empty, stands in it.
fn replaced(text: &[u8], old: &[u8], new: &[u8]) -> Vec<u8> {
    let mut made = Vec::with_capacity(text.len());
    let mut rest = text;
    while let Some(at) = rest.windows(old.len()).position(|part| part == old) {
        made.extend_from_slice(&rest[..at]);
        made.extend_from_slice(new);
        rest = &rest[at + old.len()..];
    }
    made.extend_from_slice(rest);
    made
}

/// Puts `added` in the places, in the place of one with the same path.
fn put(places: &mut Vec<Place>, added: Place) {
    places.retain(|other| other.path.as_bytes() != added.path.as_bytes());
    places.push(added);
}

/// Returns a place of the doorman's own, which has no target and no content.
pub(super) fn plain(path: &[u8], kind: Kind) -> Place {
    Place {
        path: full(path),
        kind,
        decider: None,
        target: None,
        content: None,
    }
}

/// Returns a file with the content, of which the room has a copy of its own.
pub(super) fn put_in(path: Vec<u8>, content: &[u8]) -> Place {
    Place {
        content: Some(content.to_vec().into()),
        ..plain(&path, Kind::PutIn)
    }
}

/// Returns a path that is looked up, or that the doorman itself has made.
fn full(path: &[u8]) -> FullPath {
    FullPath::new(path.to_vec()).expect("a looked-up path is full and clean")
}

/// Returns a text of a request that is taken, of a path or of the doorman itself.
fn text(bytes: &[u8]) -> Text {
    Text::new(bytes.to_vec()).expect("none of these holds a zero byte")
}

/// Returns the variables in the form that a list and an order have them.
fn variables(environment: &[(Vec<u8>, Vec<u8>)]) -> Vec<Variable> {
    environment
        .iter()
        .map(|(name, value)| Variable {
            name: text(name),
            value: text(value),
        })
        .collect()
}
