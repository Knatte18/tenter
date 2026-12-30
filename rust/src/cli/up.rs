//! Does `tenter up`, which checks the policy, brings its packs up to date, tries a tent and the proxy,
//! settles the logins, and gives the camp a new daemon.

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
use super::init::current_folder;
use super::output::{readable, tell, warn};
use super::sources::{pack_folders, tell_copied};
use super::starting::{
    Makers, Outside, check_own_places, full_path, list_for, list_question, tent_from,
};
use super::{COMMIT, Machine, kept_logins, refuse_stopping, settling, trial, unread, user};
use crate::camp::{
    Camps, Lock, NotStarted, Replacement, State, TriedTent, lock_records, records_folder,
    settled_logins,
};
use crate::camp_path::{self, POLICY_NAME, words_at};
use crate::decide::{ReadList, Unread};
use crate::finished::{List, WrittenLogin};
use crate::kernel::{self, Action};
use crate::list::Text;
use crate::packs::{Collection, Scope, Updated};
use crate::refusal::Refusal;
use crate::{daemon, limit, look_up};

/// The name of the folder that holds the policy of a project.
const TENTER_NAME: &str = "_tenter";

/// The variable that names the `_tenter` folder, or the folder around it, when no argument does.
const CONFIG_VARIABLE: &str = "TENTER_CONFIG_DIR";

/// The exit code when a login needs a yes and there is no terminal to ask in.
const LOGIN_NEEDS_YES: u8 = 3;

/// Starts the camp of the `_tenter` folder given, or of the one in the folder given.
/// Without either, the variable for it names the folder, and else the current one holds it.
/// A camp that is already started gets a new daemon, and an error in a check leaves the old one running.
/// It asks before it lets the tents use a login that is new or changed, unless `is_sure` is true.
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
    // Those that the user was shown last and said yes to.
    let mut agreed: Option<Vec<WrittenLogin>> = None;
    loop {
        let ready = start.prepare()?;
        let known = agreed.as_deref().unwrap_or_default();
        let is_agreed = settling::not_in(&ready.changed, known).is_empty();
        if agreed.is_none() || !is_agreed {
            settling::show(&ready.changed, &ready.settled);
            settling::note_old_tents(camps, &start.tenter_folder, &ready.logins)?;
        }
        if is_sure || is_agreed {
            start.start_camp(&ready)?;
            return Ok(ExitCode::SUCCESS);
        }
        if !can_ask() {
            settling::refuse_unasked().print();
            return Ok(ExitCode::from(LOGIN_NEEDS_YES));
        }
        // Every tenter run would otherwise wait for the answer too, so the files are read again after it.
        let changed = ready.changed;
        drop(ready.lock);
        settling::ask_to_settle()?;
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
    /// Every login of the policy and the packs.
    logins: Vec<WrittenLogin>,
    /// Those that were settled before.
    settled: Vec<WrittenLogin>,
    /// Those of the logins that are not settled as they are.
    changed: Vec<WrittenLogin>,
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
        let read = self.read_list(&outside, &found)?;
        // The lock binds only tenter, so an editor can have saved the policy since the path was settled from it.
        if read.files.get(POLICY_NAME) != Some(&found.policy) {
            let reason = "the policy was changed while tenter up read it, so run tenter up again";
            return Err(refuse_at(&found, reason.into()));
        }
        let makers = outside.check(self.machine)?;
        self.try_tent(&read, &makers, &found)?;
        let other_proxy = self.try_proxy(&found)?;
        let settled = self.settled_logins(&read.logins)?;
        let changed = settling::not_in(&read.logins, &settled);
        Ok(Ready {
            other_proxy,
            changed: changed.into_iter().cloned().collect(),
            logins: read.logins,
            settled,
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

    /// Makes a tent with nothing opened in it and ends it again, to see that this machine can make tents.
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
        let nothing = List::that_opens_nothing(full_path(found.path.clone())?);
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

    /// Returns the settled logins of the camp, where `logins` are those that the policy and the packs have now.
    /// A camp that has none, such as a new one, has those that were kept when it last had some.
    /// Those that cannot be read count as none, so that the user is asked about all of them again.
    fn settled_logins(&self, logins: &[WrittenLogin]) -> Result<Vec<WrittenLogin>, Refusal> {
        let kept = kept_logins(&self.tenter_folder)?;
        let camp_folder = self.camps.folder_of(&self.tenter_folder);
        let settled = settled_logins(&camp_folder).and_then(|settled| {
            if settled.is_empty() {
                kept.read()
            } else {
                Ok(settled)
            }
        });
        Ok(settled.unwrap_or_else(|failure| {
            if !logins.is_empty() {
                warn(&[&failure.text(), b", so each login counts as new".as_slice()].concat());
            }
            Vec::new()
        }))
    }

    /// Keeps the settled logins for the time after a reboot, and tells the user when that cannot be done.
    fn keep_logins(&self, logins: &[WrittenLogin]) -> Result<(), Refusal> {
        if let Err(failure) = kept_logins(&self.tenter_folder)?.replace(logins) {
            let reason =
                b", so after a reboot tenter up may ask again, or still count an earlier yes";
            warn(&[&failure.text(), reason.as_slice()].concat());
        }
        Ok(())
    }

    /// Settles the logins of the camp, gives it a new daemon and tells the user about it.
    fn start_camp(&self, ready: &Ready) -> Result<(), Refusal> {
        let path = &ready.found.path;
        let now = Timestamp::now().as_second();
        let replacement = self
            .camps
            .replace(&self.tenter_folder, path, now)
            .map_err(|reason| self.explain(reason, &ready.found))?;
        self.replace_daemon(&replacement, &ready.logins)?;
        let (say, state): (fn(&[u8]), &[u8]) = match replacement.before {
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
        if let Some(words) = &ready.other_proxy {
            warn(words);
        }
        self.note_linger();
        note_open_files();
        Ok(())
    }

    /// Stops the old daemon of a camp when it has one, keeps and settles the logins, and starts a new daemon.
    fn replace_daemon(
        &self,
        replacement: &Replacement,
        logins: &[WrittenLogin],
    ) -> Result<(), Refusal> {
        replacement
            .stop_daemon(self.machine.stop_waits)
            .map_err(|failure| {
                let reason = readable(&failure.text());
                Refusal::new(format!(
                    "the old camp daemon cannot be stopped: {reason}: run tenter up again"
                ))
            })?;
        // An earlier yes that is replaced must not outlast a daemon that does not start.
        self.keep_logins(logins)?;
        // They are written also when none has changed, since those from before can have an older form.
        replacement.settle(logins).map_err(|failure| {
            let reason = readable(&failure.text());
            Refusal::because(
                "the camp has crashed, since its logins could not be settled",
                reason,
            )
        })?;
        let environment = env::vars_os().filter_map(|(name, value)| {
            let variable: OsString = [name.as_os_str(), OsStr::new("="), &value]
                .into_iter()
                .collect();
            Text::new(variable.into_vec())
        });
        daemon::start(
            &self.machine.programs.tenter,
            &replacement.folder,
            &records_folder(&self.tenter_folder),
            environment.collect(),
        )
        .map_err(|reason| {
            Refusal::because(
                "the camp has crashed, since its new daemon did not start",
                readable(&reason),
            )
        })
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
fn named_tenter_folder(argument: Option<&OsStr>) -> Result<PathBuf, Refusal> {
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
        return find_tenter_folder(&look_up::clean(bytes_of(&folder)));
    };
    let shown = readable(named.as_bytes());
    if !Path::new(&named).is_absolute() {
        return Err(Refusal::new(format!(
            "{CONFIG_VARIABLE} must hold a full path, and holds {shown}"
        )));
    }
    find_tenter_folder(&look_up::clean(named.as_bytes()))
        .map_err(|reason| Refusal::because(&format!("{CONFIG_VARIABLE} holds {shown}"), reason))
}

/// Returns the looked-up path of the folder when it is a `_tenter` folder, and otherwise of the one in it.
fn find_tenter_folder(folder: &Path) -> Result<PathBuf, Refusal> {
    let tenter_folder = if folder.file_name() == Some(OsStr::new(TENTER_NAME)) {
        folder.to_path_buf()
    } else {
        folder.join(TENTER_NAME)
    };
    let shown = readable(bytes_of(&tenter_folder));
    match fs::symlink_metadata(&tenter_folder) {
        Err(error) if error.kind() == ErrorKind::NotFound => Err(Refusal::new(format!(
            "there is no {shown}: run tenter init to make one"
        ))),
        Err(error) => Err(Refusal::because(&shown, error)),
        Ok(found) if !found.is_dir() => Err(Refusal::new(format!(
            "{shown} must be a folder, and not a link or a file"
        ))),
        Ok(_) => fs::canonicalize(&tenter_folder).map_err(|error| Refusal::because(&shown, error)),
    }
}

/// Returns the refusal with the text after the line of the policy that names the camp's folder.
fn refuse_at(found: &camp_path::Settled, text: Vec<u8>) -> Refusal {
    Refusal::new(readable(&words_at(Some(&found.position), &text.into())))
}

/// Returns the bytes of the path.
fn bytes_of(path: &Path) -> &[u8] {
    path.as_os_str().as_bytes()
}
