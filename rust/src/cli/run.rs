//! Does `tenter run`, which makes a tent in the camp of the current folder and runs one program in it.

use std::convert::Infallible;
use std::ffi::{OsStr, OsString};
use std::fs;
use std::io::{self, ErrorKind};
use std::os::fd::AsRawFd;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::Command;

use jiff::Timestamp;
use rustix::process::Signal;

use super::certificates::certificates_for;
use super::changes::note_changes;
use super::init::current_folder;
use super::missing_places::{make_file, make_folder};
use super::output::{readable, tell, warn};
use super::outside_programs::{check_outside_programs, take_settled_programs};
use super::sources::open_sources;
use super::starting::{
    Makers, Outside, check_own_places, decider_text, full_path, list_question, refuse_at, tent_from,
};
use super::trial::{HANDED_LIST_FILE, write_new};
use super::{Machine, looked_up_folder, no_camp, refuse_stopping, unread};
use crate::camp::{
    Camp, CampProcess, Camps, FIRST_PROCESS_FILE, Files, NewTent, NotAdded, OwnTent, State,
    is_unread_tent, read_agreement, read_process,
};
use crate::camp_path::POLICY_NAME;
use crate::daemon::{self, LATE_AFTER, NotAsked, ask_to_serve};
use crate::decide::renewal::{Unfit, Writer, check_program};
use crate::decide::{ListQuestion, PROXY_PORT, ReadList, describe_links_out, is_unmatched_exclude};
use crate::doors::outside_door;
use crate::ending;
use crate::finished::{Folder, List, OutsideCommand};
use crate::held_folders;
use crate::kernel::{self, Action};
use crate::list::{self, ForProgram, Program, Relay, Text};
use crate::look_up::{as_path, parent, way_to_write};
use crate::make;
use crate::random;
use crate::refusal::Refusal;
use crate::stay::Signals;

/// The name of the proxy's socket for ordinary requests in the socket folder of each tent.
const PROXY_SOCKET: &str = "proxy";

/// How many signs stand for every real key in a tent.
const FALSE_KEY_LENGTH: usize = 26;

/// What is run in the tent.
pub struct Asked<'a> {
    /// The name or the path of the program, which is not empty.
    pub program: &'a OsStr,
    /// The arguments without the name.
    pub arguments: &'a [OsString],
    /// The folders given with `--write`, none of which is empty. Without any, nothing is narrowed.
    pub only_write: Vec<&'a OsStr>,
    /// The packs given with `--without`, each once.
    pub without: Vec<Text>,
    /// The text given with `--label`.
    pub label: Option<&'a OsStr>,
}

/// Runs the program in a tent of its own, by turning this process into the one that makes the tent.
/// It returns only when that fails, and the program was then never started.
pub fn run(camps: &Camps, machine: &Machine, asked: &Asked) -> Result<Infallible, Refusal> {
    check_label(asked.label)?;
    prepare_process()?;
    Signals::catch()
        .and_then(Signals::refuse_start_meanwhile)
        .map_err(|error| Refusal::because("the signals cannot be caught", error))?;
    let start = Start::new(camps, machine, asked)?;
    let ready = start.prepare_list()?;
    let own = start.add_tent(&ready)?;
    let Err(refusal) = start.make_tent(ready, &own);
    remove_record(own, camps);
    Err(refusal)
}

/// Removes the record of a tent that is gone or was never made, and tells the user when that fails.
pub fn remove_record(own: OwnTent, camps: &Camps) {
    if let Err(failure) = own.remove(camps) {
        let reason = b"the record of the tent cannot be removed: ";
        warn(&[reason.as_slice(), &failure.text()].concat());
    }
}

/// Refuses a label that is empty, or that does not stay on one line where it is shown.
fn check_label(label: Option<&OsStr>) -> Result<(), Refusal> {
    let is_fine = label.is_none_or(|label| {
        let text = label.to_str();
        text.is_some_and(|text| !text.is_empty() && !text.contains(char::is_control))
    });
    is_fine.then_some(()).ok_or_else(|| {
        Refusal::new("--label takes a text in UTF-8 on one line, as in --label review")
    })
}

/// Keeps the open files of this process from the programs it starts, and has the kernel keep how those end.
/// This process must have only one thread.
pub fn prepare_process() -> Result<(), Refusal> {
    // Later, other threads could open a file meanwhile.
    kernel::keep_open_files()
        .map_err(|error| Refusal::because("the open files cannot be marked", error))?;
    // A daemon that ends early must be told about, and not end this process.
    kernel::set_action(Signal::PIPE, &Action::IGNORE)
        .and_then(|_| kernel::keep_exit_statuses())
        .map_err(|error| Refusal::because("a signal cannot be set", error))
}

/// Returns the looked-up path of the current folder, and the camp that covers it.
/// It waits while that camp is getting a new daemon or a new door process, and refuses one that has crashed.
fn settled_camp(camps: &Camps) -> Result<(PathBuf, Camp), Refusal> {
    let folder = looked_up_folder()?;
    let found = camps
        .find_settled(&folder)
        .map_err(|failure| unread(&failure))?
        .ok_or_else(|| no_camp(&folder, ": run tenter up first"))?;
    if found.state == State::Crashed {
        return Err(refuse_crashed(&found));
    }
    Ok((folder, found))
}

/// Returns the refusal for a camp that has no daemon.
fn refuse_crashed(camp: &Camp) -> Refusal {
    let tenter_folder = readable(&camp.tenter_folder);
    Refusal::new(format!(
        "the camp of {tenter_folder} has crashed: run tenter up to start it again"
    ))
}

/// Tells the user that the process of the camp has not answered yet, and what helps when that lasts.
fn warn_of_late(process: CampProcess) {
    let (name, seconds) = (process.name(), LATE_AFTER.as_secs());
    let words = format!(
        "{name} has not answered for {seconds} seconds, and this command goes on waiting: \
         when it still does not answer, run tenter up in another terminal to replace it"
    );
    warn(words.as_bytes());
}

/// Where a tent is started, and for what.
pub struct Start<'a> {
    camps: &'a Camps,
    machine: &'a Machine,
    asked: &'a Asked<'a>,
    /// The looked-up path of the folder that the program starts in.
    pub folder: PathBuf,
    pub camp: Camp,
}

/// A finished list that a tent can be made from, with what it was made from.
pub struct Ready {
    pub list: List,
    /// The programs that the list was checked with.
    pub makers: Makers,
    /// The content of the policy, the packs and the ready-made files.
    files: Files,
    /// The looked-up paths of the folders given with `--write`.
    only_write: Vec<Text>,
}

impl<'a> Start<'a> {
    /// Returns the start of a tent in the current folder, in the camp that covers it.
    /// It waits while that camp is getting a new daemon or a new door process.
    pub fn new(
        camps: &'a Camps,
        machine: &'a Machine,
        asked: &'a Asked<'a>,
    ) -> Result<Self, Refusal> {
        let (folder, camp) = settled_camp(camps)?;
        Ok(Self {
            camps,
            machine,
            asked,
            folder,
            camp,
        })
    }

    /// Copies the packs that are missing, and returns the finished list.
    /// It tells the user what the list leaves out, and refuses a list that does not open the start folder.
    fn prepare_list(&self) -> Result<Ready, Refusal> {
        let outside = Outside::find();
        let question = self.question(&outside)?;
        let (_lock, read) = open_sources(&self.camp, &question)?;
        let ready = self.ready(&question, read, outside)?;
        if ready.list.every_address {
            warn(
                b"every address on the internet is open to this tent, since the policy says network: all",
            );
        }
        Ok(ready)
    }

    /// Returns the question for the finished list of the tent, which has a false key and reads only packs with a copy.
    pub fn question(&self, outside: &Outside) -> Result<ListQuestion, Refusal> {
        let mut question = list_question(
            self.machine,
            outside,
            &self.camp.tenter_folder,
            &self.camp.path,
            self.folder.as_os_str().as_bytes(),
        )?;
        question.only_write = self.only_write()?;
        question.without.clone_from(&self.asked.without);
        // Its capital letters and digits can stand in every form of a key, and it is no secret.
        let false_key = random::text(FALSE_KEY_LENGTH)
            .map_err(|error| Refusal::because("no key can be made up for the tent", error))?;
        question.false_key = Text::new(false_key.into_bytes());
        question.with_uncopied = false;
        Ok(question)
    }

    /// Checks what was read for the question, and returns the list with what makes a tent of it.
    /// It tells the user what the list leaves out, and refuses a list that does not open the start folder.
    pub fn ready(
        &self,
        question: &ListQuestion,
        read: ReadList,
        outside: Outside,
    ) -> Result<Ready, Refusal> {
        let start_folder = self.folder.as_os_str().as_bytes();
        // A program that is missing is told after what the policy and the packs refuse.
        let makers = outside.check(self.machine)?;
        let mut list = read
            .list
            .map_err(|refused| Refusal::new(readable(&refused.words())))?;
        // What cannot be read is refused with its reason when the tent is recorded.
        let camp_folder = self.camps.folder_of(as_path(&self.camp.tenter_folder));
        if let Ok(settled) = read_agreement(&camp_folder) {
            take_settled_programs(&mut list, &settled);
        }
        check_started_programs(self.camps, &list)?;
        let around = list.decide(start_folder);
        if !around.is_some_and(|place| place.kind.is_readable()) {
            let folder = readable(start_folder);
            let closer = read.closing.line_closing(start_folder).map(|line| {
                let line = readable(&decider_text(Some(line)));
                format!("{line} closes it: ")
            });
            let closer = closer.unwrap_or_default();
            return Err(Refusal::new(format!(
                "the tent does not open {folder}, where the program would start: \
                 {closer}go to a folder that the policy opens"
            )));
        }
        note_list(&list);
        let only_write = question.only_write.as_deref().unwrap_or_default();
        Ok(Ready {
            only_write: looked_up(only_write, &list.outside)?,
            list,
            makers,
            files: read.files,
        })
    }

    /// Returns the folders given with `--write` as full paths with every `..` left in them, and nothing without any.
    /// A `..` after a link leads elsewhere than the same one taken from the text.
    fn only_write(&self) -> Result<Option<Vec<Text>>, Refusal> {
        let mut full = Vec::new();
        for folder in &self.asked.only_write {
            let path = if folder.as_bytes().starts_with(b"/") {
                folder.as_bytes().to_vec()
            } else {
                let current = current_folder()
                    .map_err(|error| Refusal::because("the current folder is not known", error))?;
                [current.as_os_str().as_bytes(), folder.as_bytes()].join(&b'/')
            };
            full.push(text(path));
        }
        Ok((!full.is_empty()).then_some(full))
    }

    /// Records the tent in its camp.
    pub fn add_tent(&self, ready: &Ready) -> Result<OwnTent, Refusal> {
        let git = ready.makers.git.as_deref().unwrap_or(Path::new(""));
        let tent = NewTent {
            program: self.asked.program.as_bytes(),
            start_folder: self.folder.as_os_str().as_bytes(),
            started: Timestamp::now().as_second(),
            bwrap: ready.makers.bwrap.as_bytes(),
            git: git.as_os_str().as_bytes(),
            maker: self.machine.programs.maker.as_os_str().as_bytes(),
            without: &self.asked.without,
            only_write: &ready.only_write,
            label: self.asked.label.unwrap_or_default().as_bytes(),
        };
        let added = self.camps.add_tent(&self.camp, &tent, &ready.list);
        added.map_err(|reason| self.explain(reason))
    }

    /// Returns the refusal for a tent that the camp does not take, with what the user can do.
    fn explain(&self, reason: NotAdded) -> Refusal {
        const ADVICE: &str = "run tenter up to look at it and settle it";
        match reason {
            NotAdded::NoCamp => no_camp(&self.folder, ": run tenter up first"),
            NotAdded::Stopping => refuse_stopping(&self.camp.tenter_folder),
            NotAdded::Crashed => refuse_crashed(&self.camp),
            NotAdded::Unsettled(login) => {
                let file = readable(login.file.as_bytes());
                let address = readable(login.address.as_bytes());
                Refusal::new(format!(
                    "{file}: the login for {address}, or a line under env in that file, \
                     is not as it was settled: {ADVICE}"
                ))
            }
            NotAdded::UnsettledCommand(command) => {
                let file = readable(command.file.as_bytes());
                let name = readable(command.name.as_bytes());
                Refusal::new(format!(
                    "{file}: the command {name} under outside is not as it was settled: {ADVICE}"
                ))
            }
            NotAdded::SettledUnread(failure) => {
                let reason = readable(&failure.text());
                Refusal::new(format!(
                    "what is settled cannot be read: {reason}: {ADVICE}"
                ))
            }
            NotAdded::Failed(failure) => unread(&failure),
        }
    }

    /// Has the tent served, tells what has changed since the last one, makes the folders and files that are missing,
    /// and turns this process into the program that makes the tent.
    fn make_tent(&self, ready: Ready, own: &OwnTent) -> Result<Infallible, Refusal> {
        let Ready {
            list,
            makers,
            files,
            ..
        } = ready;
        self.have_served(own)?;
        if !list.outside.is_empty() {
            self.have_calls_taken(own)?;
        }
        let tenter_folder = as_path(&self.camp.tenter_folder);
        note_changes(tenter_folder, files, &self.asked.without)?;
        let name = self.asked.program.as_bytes();
        let arguments = self.asked.arguments.iter().cloned();
        let program = Program {
            name: text(name.to_vec()),
            path: path_of(name, &list),
            arguments: arguments.map(|one| text(one.into_vec())).collect(),
        };
        let list_file = self.hand_over(list, &makers, own, program)?;
        self.become_maker(&list_file, own)
    }

    /// Makes the folders that are missing, and returns the file with the list that the tent is made from,
    /// in which the program runs.
    pub fn hand_over(
        &self,
        list: List,
        makers: &Makers,
        own: &OwnTent,
        program: Program,
    ) -> Result<PathBuf, Refusal> {
        for missing in &list.folders_to_make {
            make_missing_folder(missing)?;
        }
        for missing in &list.files_to_make {
            make_file(&missing.path).map_err(|error| {
                let reason = format!("the file cannot be made: {error}");
                refuse_at(missing.decider.as_ref(), reason.as_bytes())
            })?;
        }
        check_own_places(&list).map_err(|words| Refusal::new(readable(&words)))?;
        let program = self.for_program(&list, own, program)?;
        let tenter_folder = as_path(&self.camp.tenter_folder);
        let policy = tenter_folder.join(OsStr::from_bytes(POLICY_NAME));
        let tent = tent_from(self.machine, makers, list, &policy)?;
        let outcome_file = path_in(own, ending::OUTCOME_FILE)?;
        let list_file = own.folder().join(HANDED_LIST_FILE);
        write_new(&list_file, &tent.written(&outcome_file, program)).map_err(|error| {
            let path = readable(list_file.as_os_str().as_bytes());
            Refusal::because(&path, error)
        })?;
        Ok(list_file)
    }

    /// Has the camp daemon serve the tent, and returns when it does.
    /// It asks again when the camp may have got another daemon meanwhile.
    pub fn have_served(&self, own: &OwnTent) -> Result<(), Refusal> {
        // The daemon that the camp had before the last request, and none before the first.
        let mut asked = None;
        loop {
            let asking = ask_to_serve(own.camp_folder(), daemon::SOCKET, own.name(), &|| {
                warn_of_late(CampProcess::Daemon);
            });
            let error = match asking {
                Ok(()) => return Ok(()),
                Err(NotAsked::Refused(reason)) => {
                    let advice = if is_unread_tent(&reason, own.name()) {
                        ": run tenter up to replace the daemon"
                    } else {
                        ""
                    };
                    let reason = readable(&reason);
                    return Err(Refusal::because(
                        "the camp daemon does not serve the tent",
                        format!("{reason}{advice}"),
                    ));
                }
                Err(NotAsked::NoAnswer(error)) => error,
            };
            let (_, camp) = settled_camp(self.camps)?;
            if camp.state == State::Stopping {
                return Err(refuse_stopping(&camp.tenter_folder));
            }
            let now = read_process(own.camp_folder(), CampProcess::Daemon)
                .map_err(|failure| unread(&failure))?;
            // A daemon that is replaced closes the connection, so one that let the time run out is not asked again.
            let is_late = matches!(error.kind(), ErrorKind::WouldBlock | ErrorKind::TimedOut);
            if is_late || now == asked {
                return Err(Refusal::because(
                    "the camp daemon does not answer, so run tenter up to replace it",
                    error,
                ));
            }
            asked = now;
        }
    }

    /// Has the door process take the calls of the tent, or tells the user that no command can run outside for it.
    fn have_calls_taken(&self, own: &OwnTent) -> Result<(), Refusal> {
        let ask = || {
            ask_to_serve(
                own.camp_folder(),
                outside_door::process::CAMP_SOCKET,
                own.name(),
                &|| warn_of_late(CampProcess::Door),
            )
        };
        let mut asked = ask();
        if matches!(&asked, Err(NotAsked::NoAnswer(error)) if error.kind() != ErrorKind::WouldBlock)
        {
            // Another process may be taking the place of one that closed the connection, and this waits for it.
            settled_camp(self.camps)?;
            asked = ask();
        }
        let reason = match asked {
            Ok(()) => return Ok(()),
            Err(NotAsked::Refused(reason)) => reason,
            Err(NotAsked::NoAnswer(error)) => error.to_string().into_bytes(),
        };
        let words: [&[u8]; 3] = [
            b"the door process does not answer (",
            &reason,
            b"), so this tent can run no command outside until you run tenter up",
        ];
        warn(&words.concat());
        Ok(())
    }

    /// Returns what the tent of the list has for the program, and what the maker becomes at the end.
    fn for_program(
        &self,
        list: &List,
        own: &OwnTent,
        program: Program,
    ) -> Result<ForProgram, Refusal> {
        let tenter = self.machine.programs.tenter.as_os_str().as_bytes();
        let end = [
            OsString::from(ending::WORD),
            own.folder().as_os_str().to_owned(),
            own.lock().as_raw_fd().to_string().into(),
        ];
        let at_end = self.machine.own_arguments.iter().cloned().chain(end);
        Ok(ForProgram {
            program,
            certificates: certificates_for(list, own.camp_folder())?,
            socket_folder: full_path(own.socket_folder().into_os_string().into_vec())?,
            relays: relays_for(list),
            first_process_file: path_in(own, FIRST_PROCESS_FILE)?,
            at_end: list::Command {
                path: full_path(tenter.to_vec())?,
                arguments: at_end.map(|one| text(one.into_vec())).collect(),
            },
        })
    }

    /// Turns this process into the program that makes the tent of the list in the file, which then holds the record.
    /// It returns only when that fails.
    fn become_maker(&self, list_file: &Path, own: &OwnTent) -> Result<Infallible, Refusal> {
        // From here on, no other program may be started, since it would hold the lock too.
        kernel::pass_on_files(&[own.lock().as_raw_fd()])
            .map_err(|error| refuse_maker(self.machine, error))?;
        let error = maker_of(self.machine, list_file).exec();
        Err(refuse_maker(self.machine, error))
    }
}

/// Returns the command that starts the program that makes the tent of the list in the file.
/// The program must also get the open lock of the tent.
pub fn maker_of(machine: &Machine, list_file: &Path) -> Command {
    let mut maker = Command::new(&machine.programs.maker);
    maker.arg(make::WORD).arg(list_file);
    maker
}

/// Returns the refusal for a program that makes the tents and cannot be started.
pub fn refuse_maker(machine: &Machine, error: io::Error) -> Refusal {
    let maker = readable(machine.programs.maker.as_os_str().as_bytes());
    let what = format!("{maker}, which makes the tents, cannot be started");
    Refusal::because(&what, error)
}

/// Makes the folder of a line that is missing, or the one that holds the place of a protected folder.
fn make_missing_folder(missing: &Folder) -> Result<(), Refusal> {
    if missing.decider.is_some() {
        return make_folder(&missing.path).map_err(|error| {
            let reason = format!("the folder cannot be made: {error}");
            refuse_at(missing.decider.as_ref(), reason.as_bytes())
        });
    }
    held_folders::make(&missing.path).map_err(|error| {
        let path = missing.path.as_bytes();
        let reason = format!(
            ": the folder, which keeps an agent from making one with this name, cannot be made: {error}"
        );
        let mut words = [path, reason.as_bytes()].concat();
        let advice = way_to_write(parent(path));
        if !advice.is_empty() {
            words.extend(advice);
            words.extend_from_slice(b", or open the checkout only for reading");
        }
        Refusal::new(readable(&words))
    })
}

/// Refuses a list with a command that tenter starts outside when an agent could replace the program of it:
/// that of a live tent, and for a command that is not for a login also that of the tent with the list.
fn check_started_programs(camps: &Camps, list: &List) -> Result<(), Refusal> {
    let renewed: Vec<_> = list
        .entries
        .iter()
        .filter_map(|entry| Some((entry, entry.login.as_ref()?.renew.as_ref()?)))
        .collect();
    if renewed.is_empty() && list.outside.is_empty() {
        return Ok(());
    }
    let tents = camps.live_tents().map_err(|failure| unread(&failure))?;
    let mut writers: Vec<Writer> = tents
        .iter()
        .filter_map(|tent| {
            Some(Writer {
                list: tent.list.as_ref()?,
                tent: Some(&tent.description),
            })
        })
        .collect();
    for (entry, renew) in renewed {
        // The list already warns about a program that cannot be started.
        let outside_path = list.outside_path.as_bytes();
        if let Err(Unfit::Replaceable { reason, .. }) =
            check_program(&renew[0], outside_path, &writers, "renew a login")
        {
            return Err(refuse_at(entry.decider.as_ref(), &reason));
        }
    }
    writers.push(Writer { list, tent: None });
    check_outside_programs(list, &writers)
}

/// Tells the user what the list says about itself, which links lead out of what it opens,
/// and which lines of the policy open and close nothing.
/// It leaves out a bare name under `exclude`.
fn note_list(list: &List) {
    for note in &list.notes {
        tell(note.as_bytes());
    }
    for warning in &list.warnings {
        warn(warning.as_bytes());
    }
    if let Some(words) = describe_links_out(list) {
        warn(&words);
    }
    let skipped = list.skipped.iter();
    // Closing a name in case it turns up is no mistake, and a warning at every start would hide the others.
    let told = skipped.filter(|skipped| skipped.in_policy && !is_unmatched_exclude(skipped));
    for skipped in told {
        let words: [&[u8]; 8] = [
            b"skipped ",
            skipped.text.as_bytes(),
            b" under ",
            skipped.key.as_bytes(),
            b" (",
            &decider_text(skipped.position.as_ref()),
            b"): ",
            skipped.reason.as_bytes(),
        ];
        warn(&words.concat());
    }
}

/// Returns the looked-up path of each of the folders. When there are commands that run outside,
/// a path with a line break is refused, since those get the paths with one on each line.
fn looked_up(folders: &[Text], commands: &[OutsideCommand]) -> Result<Vec<Text>, Refusal> {
    let paths = folders.iter().map(|folder| {
        let refused = |reason: String| {
            let what = format!("--write {}", readable(folder.as_bytes()));
            Refusal::because(&what, reason)
        };
        let path = fs::canonicalize(as_path(folder.as_bytes()))
            .map_err(|error| refused(error.to_string()))?;
        let path = path.into_os_string().into_vec();
        if !commands.is_empty() && path.contains(&b'\n') {
            return Err(refused("the path holds a line break".into()));
        }
        Ok(text(path))
    });
    paths.collect()
}

/// Returns where the program lies in the tent, and nothing when it must be looked up there.
fn path_of(name: &[u8], list: &List) -> Option<Text> {
    if name.contains(&b'/') {
        return Some(text(name.to_vec()));
    }
    let mut outside = list.outside.iter();
    if outside.any(|command| !command.is_git_doorman() && command.name.as_bytes() == name) {
        return None;
    }
    let mut programs = list.programs.iter();
    let listed = programs.find(|listed| listed.name.as_bytes() == name)?;
    Some(text(listed.path.as_bytes().to_vec()))
}

/// Returns the ports in the tent that lead to the proxy:
/// one for ordinary requests, and one for each entry that has a port of its own.
fn relays_for(list: &List) -> Vec<Relay> {
    let own_ports = list.entries.iter().filter_map(|entry| entry.local_port);
    let own = own_ports.map(|port| (port, format!("via-{port}")));
    [(PROXY_PORT, PROXY_SOCKET.to_owned())]
        .into_iter()
        .chain(own)
        .map(|(port, socket)| Relay {
            port: port.try_into().expect("no port in a list is 0"),
            socket: text(socket.into_bytes()),
        })
        .collect()
}

/// Returns the full path of the file with the name in the folder of the tent.
fn path_in(own: &OwnTent, name: &str) -> Result<list::FullPath, Refusal> {
    full_path(own.folder().join(name).into_os_string().into_vec())
}

/// Returns the bytes as a text. They must come from an argument or a path, which holds no zero byte.
pub fn text(bytes: Vec<u8>) -> Text {
    Text::new(bytes).expect("no argument and no path holds a zero byte")
}
