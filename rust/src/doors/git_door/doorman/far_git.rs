//! Runs the git that reaches another machine, outside the rooms and with the user's own login.
//!
//! It works in an empty repository of its own, which no agent can reach, and reads no setting of the agent's repository.
//! Nobody is there to answer a question, so it fails where it would ask for a password.

use std::ffi::OsStr;
use std::fs::DirBuilder;
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::DirBuilderExt;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

use rustix::event::PollFlags;

use super::PUSHES_FOLDER;
use super::maker::Folder;
use super::push_address::{Destination, SCHEMES};
use super::rooms::{Done, MOST_ANSWERED};
use super::your_settings::{Reaching, Reader};
use crate::camp::{Camps, LiveTent};
use crate::decide::renewal::{Writer, clean_path, why_file_writable};
use crate::doors::door::doorway::{Group, NotStarted, Variables};
use crate::doors::door::waiting::{Ends, Output, wait};
use crate::faults::failure;

/// How long a git that is asked to end gets, with all that it has started.
pub(super) const GRACE: Duration = Duration::from_secs(1);

/// The variables of git's own that count from the user's environment: how to reach another machine.
/// Any other could lead git elsewhere or have it write down what it sends.
const KEPT_VARIABLES: [&[u8]; 3] = [b"GIT_SSH", b"GIT_SSH_COMMAND", b"GIT_SSH_VARIANT"];

/// What the other variables of git's own that count begin with.
const KEPT_PREFIX: &[u8] = b"GIT_SSL_";

/// The variables by which a program would find a way to ask the user, or another language to fail in.
const DROPPED_VARIABLES: [&[u8]; 6] = [
    b"SSH_ASKPASS",
    b"DISPLAY",
    b"WAYLAND_DISPLAY",
    b"LANGUAGE",
    b"LC_ALL",
    b"PATH",
];

/// The settings that win over those of the user and the machine.
const FIXED_SETTINGS: [(&str, &str); 7] = [
    ("core.hooksPath", "/dev/null"),
    ("credential.interactive", "false"),
    ("gc.auto", "0"),
    ("maintenance.auto", "false"),
    ("push.followTags", "false"),
    ("push.gpgSign", "false"),
    ("push.recurseSubmodules", "no"),
];

/// A git with an empty repository of its own. All of it is gone when this is dropped.
pub(super) struct FarGit<'a> {
    git: &'a Path,
    folder: Folder,
    /// The folder with a mark for each of these gits that runs.
    marks: PathBuf,
    environment: Variables,
}

impl<'a> FarGit<'a> {
    /// Makes the repository in the folder, with names of objects that are `name_length` signs long,
    /// for a push to `to`. The login is looked for as the user's settings say it for a repository in `place`,
    /// a looked-up path. It refuses settings that an agent of a live tent could have written.
    /// The words of a refusal are not safe to print.
    pub fn open(
        yours: &Reader<'a>,
        place: &Path,
        camp_folder: &Path,
        folder: Folder,
        name_length: usize,
        to: &Destination,
        ends: &Ends,
    ) -> Result<Self, Vec<u8>> {
        const LENGTH_OF_SHA1: usize = 40;
        let marks = camp_folder.join(PUSHES_FOLDER);
        DirBuilder::new()
            .recursive(true)
            .mode(0o700)
            .create(&marks)
            .map_err(|error| failure("make", &marks, error))?;
        let far = Self {
            git: yours.git,
            environment: environment(yours, place, camp_folder, folder.path(), to)?,
            folder,
            marks,
        };
        let kind = if name_length == LENGTH_OF_SHA1 {
            "--object-format=sha1"
        } else {
            "--object-format=sha256"
        };
        let made = far.run(&["init", "--quiet", "--bare", "--template=", kind], ends)?;
        if made.code != 0 {
            let start: &[u8] = b"git could not make a repository for the push: ";
            return Err([start, made.errors.trim_ascii()].concat());
        }
        Ok(far)
    }

    /// Returns the folder of the repository.
    pub fn folder(&self) -> &Path {
        self.folder.path()
    }

    /// Runs git with the arguments, and returns when it has ended.
    /// When one of the ends comes, git is ended with all that it has started, and that is an error.
    /// What git wrote can hold a part of a login.
    pub fn run<A: AsRef<OsStr>>(&self, arguments: &[A], ends: &Ends) -> Result<Done, Vec<u8>> {
        let failed = |error: io::Error| failure("run", self.git, error);
        let (from_git, their_output) = io::pipe().map_err(failed)?;
        let (errors_from_git, their_errors) = io::pipe().map_err(failed)?;
        let mut output = Output::new(from_git, MOST_ANSWERED).map_err(failed)?;
        let mut errors = Output::new(errors_from_git, MOST_ANSWERED).map_err(failed)?;
        let mut command = Command::new(self.git);
        command
            .args(arguments)
            .current_dir(self.folder.path())
            .env_clear()
            .stdin(Stdio::null())
            .stdout(their_output)
            .stderr(their_errors);
        for (name, value) in &self.environment {
            command.env(OsStr::from_bytes(name), OsStr::from_bytes(value));
        }
        let started = Group::start(&mut command, &self.marks, GRACE);
        // The pipes would otherwise stay open here.
        drop(command);
        let mut group = started.map_err(|error| match error {
            NotStarted::Spawn(error) | NotStarted::Watch(error) => failed(error),
        })?;
        // What git has left behind, as to keep a connection for the next one, can hold the pipes open.
        let mut give_up_at: Option<Instant> = None;
        while !(give_up_at.is_some() && output.is_done() && errors.is_done()) {
            if give_up_at.is_some_and(|at| Instant::now() >= at) {
                break;
            }
            let others: &[_] = match give_up_at {
                None => &[(group.leader(), PollFlags::IN)],
                Some(_) => &[],
            };
            let outputs = &mut [&mut output, &mut errors];
            let wake = wait(None, outputs, others, ends, give_up_at).map_err(failed)?;
            if wake.has_ended {
                return Err(b"the push was cut off".to_vec());
            }
            if wake.ready.first() == Some(&true) {
                give_up_at = Some(Instant::now() + GRACE);
            }
        }
        Ok(Done {
            is_cut: output.is_cut || errors.is_cut,
            output: output.kept,
            errors: errors.kept,
            code: group.exit_code().map_err(failed)?,
        })
    }
}

/// Returns every variable of a git that works in `own`, with its settings among them.
/// The words of a refusal are not safe to print.
fn environment(
    yours: &Reader,
    place: &Path,
    camp_folder: &Path,
    own: &Path,
    to: &Destination,
) -> Result<Variables, Vec<u8>> {
    let mut variables: Variables = yours.variables.to_vec();
    variables.retain(|(name, _)| {
        let name = name.as_slice();
        if name.starts_with(b"GIT_") {
            return KEPT_VARIABLES.contains(&name) || name.starts_with(KEPT_PREFIX);
        }
        !DROPPED_VARIABLES.contains(&name)
    });
    let tents = telling_tents(camp_folder)?;
    let writers = writers_of(&tents);
    let search_path = clean_path(yours.variable(b"PATH").unwrap_or_default(), &writers).0;
    let ways = SCHEMES.join(":");
    let mut settings = reaching_settings(yours, place, &writers)?;
    rewrite_for_asking_too(&mut settings, to);
    let fixed = FIXED_SETTINGS.iter();
    settings.extend(fixed.map(|&(name, value)| (name.into(), value.into())));
    let count = settings.len().to_string();
    let own_variables: [(&str, &[u8]); 12] = [
        ("HOME", yours.home.as_os_str().as_bytes()),
        ("PATH", &search_path),
        ("LC_ALL", b"C"),
        ("GIT_DIR", own.as_os_str().as_bytes()),
        ("GIT_ALLOW_PROTOCOL", ways.as_bytes()),
        // An empty one keeps git from any other program that asks for a password.
        ("GIT_ASKPASS", b""),
        ("GIT_TERMINAL_PROMPT", b"0"),
        ("SSH_ASKPASS_REQUIRE", b"never"),
        ("GCM_INTERACTIVE", b"never"),
        // The settings of the user and the machine that count are handed over, checked, so git reads no file of them.
        ("GIT_CONFIG_GLOBAL", b"/dev/null"),
        ("GIT_CONFIG_NOSYSTEM", b"1"),
        ("GIT_CONFIG_COUNT", count.as_bytes()),
    ];
    variables.retain(|(name, _)| {
        let mut own = own_variables.iter();
        !own.any(|(one, _)| one.as_bytes() == name)
    });
    let own_variables = own_variables.iter();
    variables.extend(own_variables.map(|&(name, value)| (name.into(), value.to_vec())));
    for (number, (name, value)) in settings.into_iter().enumerate() {
        variables.push((format!("GIT_CONFIG_KEY_{number}").into_bytes(), name));
        variables.push((format!("GIT_CONFIG_VALUE_{number}").into_bytes(), value));
    }
    Ok(variables)
}

/// Returns the settings of the machine and of yours about reaching another one, as they count in `place`,
/// each as its name and value.
/// It refuses when an agent of one of the writers could have written a file that one of them stands in,
/// or one that includes a file.
fn reaching_settings(
    yours: &Reader,
    place: &Path,
    writers: &[Writer],
) -> Result<Variables, Vec<u8>> {
    let mut settings = Vec::new();
    for Reaching { file, name, value } in yours.for_reaching_others(place)? {
        if let Some(why) = why_file_writable(&file, writers) {
            let words: [&[u8]; 4] = [
                b"a push reads ",
                file.as_os_str().as_bytes(),
                b" among your settings for git or those of the machine, and an agent could have written it, since ",
                &why,
            ];
            return Err(words.concat());
        }
        // The files are read already, and git would include them once more.
        if !name.starts_with(b"include") {
            settings.push((name, value));
        }
    }
    Ok(settings)
}

/// Leaves of the settings that turn one address into another those by which git pushes to `to`,
/// named so that git asks at the same place. An address for a push alone is turned only by `insteadOf`.
fn rewrite_for_asking_too(settings: &mut Variables, to: &Destination) {
    const ALWAYS: &[u8] = b".insteadof";
    const FOR_A_PUSH: &[u8] = b".pushinsteadof";
    let rewrites = |name: &[u8], ending: &[u8]| name.starts_with(b"url.") && name.ends_with(ending);
    let address = to.address.as_bytes();
    let is_turned_for_a_push = !to.is_push_url
        && settings
            .iter()
            .any(|(name, value)| rewrites(name, FOR_A_PUSH) && address.starts_with(value));
    // Git pushes by the one kind or the other, never by both.
    let dropped = if is_turned_for_a_push {
        ALWAYS
    } else {
        FOR_A_PUSH
    };
    settings.retain(|(name, _)| !rewrites(name, dropped));
    for (name, _) in settings.iter_mut() {
        if rewrites(name, FOR_A_PUSH) {
            name.truncate(name.len() - FOR_A_PUSH.len());
            name.extend_from_slice(ALWAYS);
        }
    }
}

/// Returns the live tents of every camp. It refuses while one of them does not say where its agent can write.
fn telling_tents(camp_folder: &Path) -> Result<Vec<LiveTent>, Vec<u8>> {
    let camps = Camps {
        // A camp's folder lies in the runtime folder.
        folder: camp_folder.parent().unwrap_or(camp_folder).into(),
    };
    let tents = camps.live_tents().map_err(|failure| failure.text())?;
    let writer_of = |tent: &'_ LiveTent| {
        let list = tent.list.as_ref();
        list.is_some_and(|list| !list.widest.is_empty())
    };
    if !tents.iter().all(writer_of) {
        return Err(
            b"a live tent does not say where its agent can write, so nothing is pushed while it lives: \
              someone outside must start it again"
                .to_vec(),
        );
    }
    Ok(tents)
}

/// Returns each of the tents that has a list as one whose agent can write.
fn writers_of(tents: &[LiveTent]) -> Vec<Writer<'_>> {
    let writers = tents.iter().filter_map(|tent| {
        Some(Writer {
            list: tent.list.as_ref()?,
            tent: Some(&tent.description),
        })
    });
    writers.collect()
}

/// Returns the error for a file of the git's own that could not be written.
pub(super) fn not_written(path: &Path, error: io::Error) -> Vec<u8> {
    if error.kind() == ErrorKind::StorageFull {
        let start: &[u8] = b"there is no room for the commits in ";
        return [start, path.as_os_str().as_bytes()].concat();
    }
    failure("write", path, error)
}
