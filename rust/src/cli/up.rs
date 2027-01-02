//! Does `tenter up`, which checks the policy, brings its packs up to date, tries a tent and the proxy,
//! settles the logins, the commands for outside and the addresses to push to, and gives the camp a new daemon,
//! or only a new door process when nothing else is wrong with it.

use std::env;
use std::ffi::{OsStr, OsString};
use std::fs;
use std::io::ErrorKind;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::path::{Path, PathBuf};
use std::process::{self, ExitCode};

use jiff::Timestamp;
use rustix::process::Signal;

use super::ask::can_ask;
use super::init::{command_for, current_folder, no_folder};
use super::output::{readable, tell, warn};
use super::outside_programs::check_outside_programs;
use super::push_addresses::{Pushes, find_pushes};
use super::sources::{pack_folders, tell_copied};
use super::starting::{
    Makers, Outside, check_own_places, full_path, list_for, list_question, tent_from,
};
use super::{COMMIT, Machine, kept_agreement, refuse_stopping, settling, trial, unread, user};
use crate::camp::{
    Basis, CampProcess, Camps, Failure, Lock, NotStarted, Replacement, State, TriedTent,
    lock_records, read_agreement, records_folder, started_at,
};
use crate::camp_path::{self, POLICY_NAME, words_at};
use crate::decide::renewal::Writer;
use crate::decide::{ReadList, Unread};
use crate::doors::outside_door;
use crate::doors::outside_door::process::stop_left_commands;
use crate::faults::{self, Faults};
use crate::finished::{Agreement, List};
use crate::kernel::{self, Action};
use crate::list::Text;
use crate::packs::{Collection, Scope, Updated};
use crate::refusal::Refusal;
use crate::{daemon, limit, look_up};

/// The name of the folder that holds the policy of a project.
pub(super) const TENTER_NAME: &str = "_tenter";

/// The variable that names the `_tenter` folder, or the folder around it, when no argument does.
const CONFIG_VARIABLE: &str = "TENTER_CONFIG_DIR";

/// The exit code when something needs a yes and there is no terminal to ask in.
const NEEDS_YES: u8 = 3;

/// Starts the camp of the `_tenter` folder given, or of the one in the folder given.
/// Without either, the variable for it names the folder, and else the current one holds it.
/// A camp that is already started gets a new daemon, and an error in a check leaves the old one running.
/// When only its door process has ended, and the daemon was started from the same as now, it gets only that anew.
/// It asks before it lets the tents use a login, a command for outside or an address to push to
/// that is new or changed,
/// unless `is_sure` is true.
/// The exit code tells whether the camp is started, or waits for a yes that nobody could be asked for.
pub fn up(
    camps: &Camps,
    machine: &Machine,
    folder: Option<&OsStr>,
    is_sure: bool,
) -> Result<ExitCode, Refusal> {
    // A daemon that ends early must be told about, and not end this process.
    kernel::set_action(Signal::PIPE, &Action::IGNORE)
        .and_then(|_| kernel::keep_exit_statuses())
        .map_err(|error| Refusal::because("a signal cannot be set", error))?;
    let start = Start {
        camps,
        machine,
        tenter_folder: named_tenter_folder(folder)?,
    };
    // What the user was shown last and said yes to.
    let mut agreed: Option<Agreement> = None;
    let mut has_told_unread = false;
    loop {
        let ready = start.prepare()?;
        if let Some(words) = &ready.unread_settled
            && !has_told_unread
        {
            warn(words);
            has_told_unread = true;
        }
        let is_agreed = match &agreed {
            Some(agreed) => ready.changed.without_known(agreed).is_empty(),
            None => ready.changed.is_empty(),
        };
        if agreed.is_none() || !is_agreed {
            settling::show(&ready.changed, &ready.settled);
            settling::note_old_tents(camps, &start.tenter_folder, &ready.agreement)?;
        }
        if is_sure || is_agreed {
            start.start_camp(ready)?;
            return Ok(ExitCode::SUCCESS);
        }
        if !can_ask() {
            settling::refuse_unasked(&ready.changed).print();
            return Ok(ExitCode::from(NEEDS_YES));
        }
        // Every tenter run would otherwise wait for the answer too, so the files are read again after it.
        let changed = ready.changed;
        drop(ready.lock);
        settling::ask_to_settle(&changed)?;
        agreed = Some(changed);
    }
}

/// What a camp is started from.
struct Start<'a> {
    camps: &'a Camps,
    machine: &'a Machine,
    /// The looked-up path of the `_tenter` folder.
    tenter_folder: PathBuf,
}

/// A camp that has passed every check and can be started.
struct Ready {
    /// Keeps every other tenter from changing the files that were read.
    lock: Lock,
    found: camp_path::Settled,
    basis: Basis,
    /// Everything that the policy and the packs open and that needs a yes.
    agreement: Agreement,
    /// The words that tell the user about each repository that no agent can push from.
    unpushable: Vec<Vec<u8>>,
    /// What was settled before.
    settled: Agreement,
    /// The words that tell the user why nothing counts as settled, when what was settled cannot be read
    /// and something needs a yes.
    unread_settled: Option<Vec<u8>>,
    /// What of the agreement is not settled as it is.
    changed: Agreement,
    /// The words that tell the user that the proxy was built from another commit, when it was.
    other_proxy: Option<Vec<u8>>,
}

impl Start<'_> {
    /// Reads and checks what the camp is started with, and brings its packs up to date.
    fn prepare(&self) -> Result<Ready, Refusal> {
        let lock = lock_records(&self.tenter_folder).map_err(|failure| unread(&failure))?;
        let folder = full_path(bytes_of(&self.tenter_folder).to_vec())?;
        // Every policy that cannot be read stops here, before anything is written.
        let found =
            camp_path::settle(&folder).map_err(|reason| Refusal::new(readable(&reason.words())))?;
        self.update_packs(&found)?;
        let outside = Outside::find();
        let mut read = self.read_list(&outside, &found)?;
        // The lock binds only tenter, so an editor can have saved the policy since the path was settled from it.
        if read.files.get(POLICY_NAME) != Some(&found.policy) {
            let reason = "the policy was changed while tenter up read it, so run tenter up again";
            return Err(refuse_at(&found, reason.into()));
        }
        if let Ok(list) = &read.list {
            check_outside_programs(list, &[Writer { list, tent: None }])?;
        }
        let makers = outside.check(self.machine)?;
        self.try_tent(&read, &makers, &found)?;
        let pushes = match (&read.list, &makers.git) {
            (Ok(list), Some(git)) => find_pushes(list, git),
            _ => Pushes::default(),
        };
        read.agreement.pushes = pushes.addresses;
        // A program that is replaced after this look counts as another one the next time.
        let programs = &self.machine.programs;
        let programs = [&programs.tenter, &programs.maker, &programs.proxy].map(PathBuf::as_path);
        let basis = Basis::of(&read.files, &read.agreement, &programs)
            .map_err(|failure| unread(&failure))?;
        let other_proxy = self.try_proxy(&found)?;
        let (settled, unread_settled) = match self.settled_before()? {
            Ok(settled) => (settled, None),
            Err(failure) => {
                let end =
                    b", so each login, each command under outside and each address to push to \
                    needs your yes once more";
                let words = [&failure.text(), end.as_slice()].concat();
                let needs_yes = !read.agreement.is_empty();
                (Agreement::default(), needs_yes.then_some(words))
            }
        };
        Ok(Ready {
            other_proxy,
            unread_settled,
            changed: read.agreement.without_known(&settled),
            agreement: read.agreement,
            unpushable: pushes.refused,
            settled,
            basis,
            found,
            lock,
        })
    }

    /// Finishes a copying that was cut off, brings the shipped packs in use up to date, and tells the user about it.
    fn update_packs(&self, found: &camp_path::Settled) -> Result<(), Refusal> {
        let folders = pack_folders(&self.tenter_folder);
        let names: Vec<&[u8]> = found.packs.iter().map(String::as_bytes).collect();
        let mut done = Updated::default();
        let result =
            Collection::shipped().bring_up_to_date(&names, Scope::Old, &folders, &mut done);
        tell_copied(&done, &folders);
        for name in &done.replaced {
            let words: [&[u8]; 5] = [
                b"replaced the pack ",
                name.as_bytes(),
                b" in ",
                bytes_of(&folders.packs),
                b", which nobody had changed, with the one of this tenter",
            ];
            tell(&words.concat());
        }
        for name in &done.kept {
            let (file, shipped) = (folders.copy_of(name), folders.shipped_copy_of(name));
            let words: [&[u8]; 6] = [
                b"kept the pack ",
                name.as_bytes(),
                b", which differs from the one of this tenter: compare ",
                bytes_of(&file),
                b" with ",
                bytes_of(&shipped),
            ];
            warn(&words.concat());
        }
        result.map_err(|failure| Refusal::new(readable(&failure.reason)))
    }

    /// Returns what the policy and its packs give for a tent that starts where the camp lies.
    fn read_list(
        &self,
        outside: &Outside,
        found: &camp_path::Settled,
    ) -> Result<ReadList, Refusal> {
        let tenter_folder = bytes_of(&self.tenter_folder);
        let question = list_question(
            self.machine,
            outside,
            tenter_folder,
            &found.path,
            &found.path,
        )?;
        list_for(&question).map_err(|unread| match unread {
            Unread::Refused(reason) => Refusal::new(readable(&reason.words())),
            Unread::Unready { .. } => Refusal::new(
                "the packs were changed while tenter up copied them, so run tenter up again",
            ),
        })
    }

    /// Makes a tent with nothing opened in it and ends it again, to see that this machine can make tents
    /// with the limit on memory that the lines set.
    /// When the lines that were read give no tent, it tells the user and starts no program.
    fn try_tent(
        &self,
        read: &ReadList,
        makers: &Makers,
        found: &camp_path::Settled,
    ) -> Result<(), Refusal> {
        // The list is made only for its checks: no program may be started from where an agent can write.
        let list = match &read.list {
            Ok(list) => list,
            Err(refused) => {
                let start = b"tenter has not tried whether this machine can make tents, \
                    since this policy gives none here: ";
                warn(&[start.as_slice(), &refused.words()].concat());
                return Ok(());
            }
        };
        // Such a line stops every program, but says nothing about where bwrap lies, so the machine is still tried.
        if let Err(words) = check_own_places(list) {
            warn(&words);
        }
        let mut nothing = List::that_opens_nothing(full_path(found.path.clone())?);
        // A machine that cannot set the limit refuses every start, so it is found out here.
        nothing.memory.clone_from(&list.memory);
        let policy = self.tenter_folder.join(OsStr::from_bytes(POLICY_NAME));
        let tent = tent_from(self.machine, makers, nothing, &policy)?;
        self.in_tried_folder(found, |tried| {
            trial::try_tent(&self.machine.programs.maker, tent, &tried.folder)
        })
    }

    /// Starts the proxy and ends it again, since the old daemon must live on when the new one could not start it.
    /// It returns the words that tell the user that the proxy was built from another commit, when it was.
    fn try_proxy(&self, found: &camp_path::Settled) -> Result<Option<Vec<u8>>, Refusal> {
        let records = records_folder(&self.tenter_folder);
        let commit = self.in_tried_folder(found, |tried| {
            trial::try_proxy(self.machine, tried, &records)
        })?;
        Ok(commit.and_then(|commit| words_on_other_commit(&self.machine.programs.proxy, &commit)))
    }

    /// Does the work with a folder that belongs to no camp, and removes the folder after it.
    fn in_tried_folder<Done>(
        &self,
        found: &camp_path::Settled,
        work: impl FnOnce(&TriedTent) -> Result<Done, Refusal>,
    ) -> Result<Done, Refusal> {
        let tried = self
            .camps
            .add_tried_tent(&process::id().to_string())
            .map_err(|reason| self.explain(reason, found))?;
        let went = work(&tried);
        let removed = self.camps.remove_tried_tent(tried);
        let done = went?;
        removed.map_err(|failure| unread(&failure))?;
        Ok(done)
    }

    /// Returns what is settled for the camp, or why that cannot be read.
    /// A camp with nothing settled, such as a new one, has what was kept when it last had something.
    fn settled_before(&self) -> Result<Result<Agreement, Failure>, Refusal> {
        let kept = kept_agreement(&self.tenter_folder)?;
        let camp_folder = self.camps.folder_of(&self.tenter_folder);
        Ok(read_agreement(&camp_folder).and_then(|settled| {
            if settled.is_empty() {
                kept.read()
            } else {
                Ok(settled)
            }
        }))
    }

    /// Keeps the agreement for the time after a reboot, and tells the user when that cannot be done.
    fn keep(&self, agreement: &Agreement) -> Result<(), Refusal> {
        if let Err(failure) = kept_agreement(&self.tenter_folder)?.replace(agreement) {
            let reason =
                b", so after a reboot tenter up may ask again, or still count an earlier yes";
            warn(&[&failure.text(), reason.as_slice()].concat());
        }
        Ok(())
    }

    /// Settles what the camp needs a yes for, gives it the processes that it needs anew and tells the user about it.
    fn start_camp(&self, ready: Ready) -> Result<(), Refusal> {
        let path = &ready.found.path;
        let now = Timestamp::now().as_second();
        let replacement = self
            .camps
            .replace(&self.tenter_folder, path, now)
            .map_err(|reason| self.explain(reason, &ready.found))?;
        // A daemon whose process lives can still hang or be ending, so it is asked too.
        let lacks_only_door = replacement
            .lacks_only_door(&ready.basis)
            .map_err(|failure| unread(&failure))?
            && daemon::is_answering(&replacement.folder);
        // The new process writes its own start over that of the one that ended.
        if lacks_only_door {
            self.warn_of_untold_end(&replacement, CampProcess::Door);
            self.replace_door(&replacement, &ready.agreement)?;
        } else {
            if replacement.before == Some(State::Crashed) {
                self.warn_of_untold_end(&replacement, CampProcess::Daemon);
            }
            self.replace_daemon(&replacement, &ready.agreement, ready.basis)?;
        }
        let (say, state): (fn(&[u8]), &[u8]) = match replacement.before {
            _ if lacks_only_door => (
                warn,
                b" had lost its door process, has a new one beside the same camp daemon, and covers ",
            ),
            None => (tell, b" is started, and covers "),
            Some(State::Crashed) => (warn, b" had crashed, is started again, and covers "),
            Some(_) => (
                tell,
                b" was already started, has a new camp daemon, and covers ",
            ),
        };
        say(&[b"the camp of ", bytes_of(&self.tenter_folder), state, path].concat());
        for tent in &replacement.unserved {
            let reason = b", was made by another version of tenter, \
                so it has no network and no commits until you start it again";
            warn(&[tent.as_slice(), reason].concat());
        }
        for words in ready.unpushable.iter().chain(&ready.other_proxy) {
            warn(words);
        }
        if ready.found.lacks_git_line {
            tell(
                b"the policy lists the pack git and has no line git, so an agent can only read where .git is locked: \
                  tenter add git lets it commit, and an empty list, git: [], says that it shall not",
            );
        }
        self.note_linger();
        note_open_files();
        Ok(())
    }

    /// Tells the user when the file of faults does not say why the process of the camp ended, which must be gone.
    fn warn_of_untold_end(&self, replacement: &Replacement, process: CampProcess) {
        let records = records_folder(&self.tenter_folder);
        let file = records.join(faults::FILE);
        let Some(start) = started_at(&replacement.folder, process) else {
            return;
        };
        if Faults::new(records, process.name()).tell_end_since(start) {
            return;
        }
        let words: [&[u8]; 5] = [
            b"nothing in ",
            bytes_of(&file),
            b" tells why ",
            process.name().as_bytes(),
            b" ended: something outside tenter may have ended it, as the kernel does when memory runs out, \
              or an earlier tenter up ended it and did not finish",
        ];
        warn(&words.concat());
    }

    /// Stops the old processes of a camp, keeps and settles the agreement, and starts a new daemon,
    /// and a new door process when the agreement has commands for it.
    fn replace_daemon(
        &self,
        replacement: &Replacement,
        agreement: &Agreement,
        basis: Basis,
    ) -> Result<(), Refusal> {
        for process in [CampProcess::Door, CampProcess::Daemon] {
            self.stop_old(replacement, process)?;
        }
        let failed = "the camp has crashed, since what needs a yes could not be settled";
        self.settle(replacement, agreement, failed)?;
        self.start_process(replacement, daemon::WORD)
            .map_err(|reason| {
                Refusal::because(
                    "the camp has crashed, since its new daemon did not start",
                    readable(&reason),
                )
            })?;
        if agreement.outside.is_empty() {
            // A door process that was killed can have left commands of the earlier policy.
            if let Err(error) =
                stop_left_commands(&replacement.folder, self.machine.stop_waits.asked)
            {
                // Running tenter up again would not end it.
                warn(format!("a command that ran outside may still run: {error}").as_bytes());
            }
            return Ok(());
        }
        if let Err(failure) = replacement.note_basis(basis) {
            let end =
                b", so when only the door process ends, tenter up replaces the camp daemon too";
            warn(&[&failure.text(), end.as_slice()].concat());
        }
        self.start_door(replacement)
    }

    /// Clears up after the door process that has ended, keeps and settles the agreement, and starts a new one.
    /// The daemon of the camp stays as it is.
    fn replace_door(
        &self,
        replacement: &Replacement,
        agreement: &Agreement,
    ) -> Result<(), Refusal> {
        self.stop_old(replacement, CampProcess::Door)?;
        let failed =
            "no tent can run a command outside, since what needs a yes could not be settled";
        self.settle(replacement, agreement, failed)?;
        self.start_door(replacement)
    }

    /// Ends the process that the camp has from before, and returns when it and its lock are gone.
    fn stop_old(&self, replacement: &Replacement, process: CampProcess) -> Result<(), Refusal> {
        replacement
            .stop_process(process, self.machine.stop_waits)
            .map_err(|failure| {
                let (name, reason) = (process.name(), readable(&failure.text()));
                Refusal::new(format!(
                    "{name} from before cannot be stopped: {reason}: run tenter up again"
                ))
            })
    }

    /// Keeps the agreement and settles it for the camp. `failed` begins the refusal when it cannot be settled.
    fn settle(
        &self,
        replacement: &Replacement,
        agreement: &Agreement,
        failed: &str,
    ) -> Result<(), Refusal> {
        // An earlier yes that is replaced must not outlast a daemon that does not start.
        self.keep(agreement)?;
        // It is written also when nothing has changed, since what is there can have an older form.
        replacement
            .settle(agreement)
            .map_err(|failure| Refusal::because(failed, readable(&failure.text())))
    }

    /// Starts the door process of the camp, which must have none.
    fn start_door(&self, replacement: &Replacement) -> Result<(), Refusal> {
        self.start_process(replacement, outside_door::process::WORD)
            .map_err(|reason| {
                Refusal::because(
                    "the camp runs, but no tent can run a command outside, since the door process did not start",
                    readable(&reason),
                )
            })
    }

    /// Starts the process of the camp that the word asks for, with the variables of this one,
    /// and returns when it serves the live tents. The words of an error are not safe to print.
    fn start_process(&self, replacement: &Replacement, word: &str) -> Result<(), Vec<u8>> {
        let environment = env::vars_os().filter_map(|(name, value)| {
            let variable: OsString = [name.as_os_str(), OsStr::new("="), &value]
                .into_iter()
                .collect();
            Text::new(variable.into_vec())
        });
        daemon::start(
            &self.machine.programs.tenter,
            word,
            &replacement.folder,
            &records_folder(&self.tenter_folder),
            environment.collect(),
        )
    }

    /// Returns the refusal for a camp that is not started, with what the user can do.
    /// It names the line of the policy that names the camp's folder, when that line is the reason.
    fn explain(&self, reason: NotStarted, found: &camp_path::Settled) -> Refusal {
        match reason {
            NotStarted::NoSession => {
                let runtime_folder = &self.machine.runtime_folder;
                let folder = runtime_folder.parent().unwrap_or(runtime_folder);
                let folder = readable(bytes_of(folder));
                Refusal::new(format!(
                    "there is no folder {folder}, which the system makes when you log in: \
                     log in as this user, and not with su or sudo"
                ))
            }
            NotStarted::Overlaps {
                path,
                other_path,
                other_tenter_folder,
            } => {
                let words: [&[u8]; 6] = [
                    &path,
                    b" overlaps ",
                    &other_path,
                    b", which the camp of ",
                    &other_tenter_folder,
                    b" covers: a folder has at most one camp, so stop that one with tenter down first",
                ];
                refuse_at(found, words.concat())
            }
            NotStarted::MayOverlap {
                path,
                other_tenter_folder,
                failure,
            } => {
                let other = if other_tenter_folder.is_empty() {
                    b"another camp".to_vec()
                } else {
                    [b"the camp of ".as_slice(), &other_tenter_folder].concat()
                };
                let words: [&[u8]; 5] = [
                    &path,
                    b" may overlap what ",
                    &other,
                    b" covers: ",
                    &failure.text(),
                ];
                refuse_at(found, words.concat())
            }
            NotStarted::Moved { before, now } => {
                let words: [&[u8]; 7] = [
                    b"the camp was started for ",
                    &before,
                    b", and the policy now leads to ",
                    &now,
                    b": run tenter down in ",
                    &before,
                    b" first",
                ];
                refuse_at(found, words.concat())
            }
            NotStarted::Stopping => refuse_stopping(bytes_of(&self.tenter_folder)),
            NotStarted::Failed(failure) => unread(&failure),
        }
    }

    /// Says so when the camp ends with the user's last login.
    fn note_linger(&self) {
        let unknown = |reason: String| {
            let start = "tenter cannot tell whether the camp lives on when you log out";
            warn(format!("{start}: {reason}").as_bytes());
        };
        let owner = match user::name_of(self.machine.user_number) {
            Ok(owner) => owner,
            Err(refusal) => return unknown(refusal.to_string()),
        };
        let mark = self
            .machine
            .linger_folder
            .join(OsStr::from_bytes(owner.as_bytes()));
        match fs::metadata(mark) {
            Err(error) if error.kind() == ErrorKind::NotFound => warn(
                b"the camp is gone when you log out everywhere: run loginctl enable-linger once to keep it",
            ),
            Err(error) => unknown(error.to_string()),
            Ok(_) => {}
        }
    }
}

/// Returns the words that tell the user that the proxy at the path was built from the commit, and tenter from another.
/// There are none when the two are the same, or when the commit of tenter is not known.
fn words_on_other_commit(proxy: &Path, commit: &[u8]) -> Option<Vec<u8>> {
    const SHOWN: usize = 12;
    let own = COMMIT.as_bytes();
    if own.is_empty() || own == commit {
        return None;
    }
    let short = |commit: &[u8]| commit[..commit.len().min(SHOWN)].to_vec();
    let words: [&[u8]; 6] = [
        bytes_of(proxy),
        b" was built from commit ",
        &short(commit),
        b", and tenter from ",
        &short(own),
        b": install both from the same version, and run tenter up again",
    ];
    Some(words.concat())
}

/// Says so when the camp's proxy cannot have the open files that several busy tents take.
fn note_open_files() {
    // A tent has at most this many connections at once.
    const CONNECTIONS: u64 = 256;
    // Each connection of a tent takes one open file towards the tent and one towards the server.
    const TENTS: u64 = 8;
    const FILES_OF_PROGRAM: u64 = 64;
    const NEEDED: u64 = TENTS * 2 * CONNECTIONS + FILES_OF_PROGRAM;
    if let Some(limit) = limit::hard().filter(|limit| *limit < NEEDED) {
        warn(
            format!(
                "the hard limit on open files, which ulimit -Hn shows, is {limit}, \
                 and {TENTS} tents that use the network as much as they can need {NEEDED}: \
                 raise it, and run tenter up again"
            )
            .as_bytes(),
        );
    }
}

/// Returns the looked-up path of the `_tenter` folder that a camp is to be started from.
pub(super) fn named_tenter_folder(argument: Option<&OsStr>) -> Result<PathBuf, Refusal> {
    let named = env::var_os(CONFIG_VARIABLE).filter(|named| !named.is_empty());
    let (None, Some(named)) = (argument, named) else {
        let argument = Path::new(argument.unwrap_or_default());
        // A full path needs no current folder, which can be deleted.
        let folder = if argument.is_absolute() {
            argument.to_path_buf()
        } else {
            current_folder()
                .map_err(|error| Refusal::because("the current folder is not known", error))?
                .join(argument)
        };
        // A .. is taken as written, also after a link.
        return find_tenter_folder(&look_up::clean(bytes_of(&folder)), argument);
    };
    let shown = readable(named.as_bytes());
    if !Path::new(&named).is_absolute() {
        return Err(Refusal::new(format!(
            "{CONFIG_VARIABLE} must hold a full path, and holds {shown}"
        )));
    }
    find_tenter_folder(&look_up::clean(named.as_bytes()), Path::new(&named))
        .map_err(|reason| Refusal::because(&format!("{CONFIG_VARIABLE} holds {shown}"), reason))
}

/// Returns the looked-up path of the folder when it is a `_tenter` folder, and otherwise of the one in it.
/// `given` is the folder as the user wrote it, and empty when they wrote none.
fn find_tenter_folder(folder: &Path, given: &Path) -> Result<PathBuf, Refusal> {
    let tenter_folder = if folder.file_name() == Some(OsStr::new(TENTER_NAME)) {
        folder.to_path_buf()
    } else {
        folder.join(TENTER_NAME)
    };
    let shown = readable(bytes_of(&tenter_folder));
    match fs::symlink_metadata(&tenter_folder) {
        Err(error) if error.kind() == ErrorKind::NotFound => {
            Err(refuse_missing(&tenter_folder, given))
        }
        Err(error) => Err(Refusal::because(&shown, error)),
        Ok(found) if !found.is_dir() => Err(Refusal::new(format!(
            "{shown} must be a folder, and not a link or a file"
        ))),
        Ok(_) => fs::canonicalize(&tenter_folder).map_err(|error| Refusal::because(&shown, error)),
    }
}

/// Returns the refusal for a `_tenter` folder that does not exist, with the command that leads to a policy.
/// `given` is the folder as the user wrote it, and empty when they wrote none.
fn refuse_missing(tenter_folder: &Path, given: &Path) -> Refusal {
    let project = tenter_folder.parent().unwrap_or(tenter_folder);
    // A camp covers looked-up paths, so what lies above a link to the folder says nothing about it.
    let looked_up = match fs::canonicalize(project) {
        Err(error) if error.kind() == ErrorKind::NotFound => return no_folder(project),
        Err(error) => return Refusal::because(&readable(bytes_of(project)), error),
        Ok(looked_up) => looked_up,
    };
    let above = looked_up
        .ancestors()
        .skip(1)
        .find(|folder| look_up::is_folder(bytes_of(&folder.join(TENTER_NAME))));
    let missing = bytes_of(tenter_folder);
    let words = if let Some(above) = above {
        let words: [&[u8]; 6] = [
            b"there is no ",
            missing,
            b", but there is a _tenter in ",
            bytes_of(above),
            b": run ",
            &command_for("tenter up", above),
        ];
        words.concat()
    } else {
        let is_tenter_folder = given.file_name() == Some(OsStr::new(TENTER_NAME));
        let around = given.parent().filter(|_| is_tenter_folder);
        let command = command_for("tenter init", around.unwrap_or(given));
        let words: [&[u8]; 5] = [
            b"there is no ",
            missing,
            b": run ",
            &command,
            b" to make one",
        ];
        words.concat()
    };
    Refusal::new(readable(&words))
}

/// Returns the refusal with the text after the line of the policy that names the camp's folder.
fn refuse_at(found: &camp_path::Settled, text: Vec<u8>) -> Refusal {
    Refusal::new(readable(&words_at(Some(&found.position), &text.into())))
}

/// Returns the bytes of the path.
fn bytes_of(path: &Path) -> &[u8] {
    path.as_os_str().as_bytes()
}
