//! Reads the names and addresses that your own git settings give to commits in a repository, your ignore file,
//! and which filters are described outside the repository. It runs the real git for that, outside the tents, and in a git folder that an agent may have made.
//! That git starts no program and writes nothing, and it is stopped when it takes too long.

use std::collections::{BTreeMap, BTreeSet};
use std::ffi::OsStr;
use std::io::{self, ErrorKind};
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitStatus, Stdio};
use std::time::{Duration, Instant};

use rustix::event::PollFlags;
use rustix::fs::{Access, access};
use rustix::io::Errno;

use super::attributes::read_ordinary_file;
use super::rooms::MOST_ANSWERED;
use super::settings::{FILTER_PREFIX, cut_name};
use crate::doors::door::waiting::{Ends, Output, Running, how_it_ended, wait};
use crate::faults::failure;
use crate::finished::List;
use crate::look_up::{as_path, clean, look_up};
use crate::repositories::around;

/// Matches the settings that name you.
const NAMES: &str = r"^(user|author|committer)\.(name|email)$";

/// The setting that names your ignore file, as git writes it.
const IGNORE_SETTING: &[u8] = b"core.excludesfile";

/// Matches the setting that names your ignore file.
const IGNORE_PATTERN: &str = r"^core\.excludesfile$";

/// Matches the settings that describe a filter, and the lines that include a file by what a repository has.
const FILTER_PATTERN: &str = r"^(filter\.|includeif\.hasconfig:)";

/// What the name of a line that includes a file by what a repository has begins with, as git writes it.
const INCLUDE_BY_CONFIG: &[u8] = b"includeif.hasconfig:";

/// The variable that names the settings of the whole machine.
const SYSTEM_SETTINGS: &str = "GIT_CONFIG_SYSTEM";

/// The exit code of a git that found no setting.
const NONE_FOUND: i32 = 1;

/// Reads the settings of one user.
pub struct Reader<'a> {
    /// The full path of the real git, which must lie where no agent can write.
    pub git: &'a Path,
    /// The full path of the user's home folder.
    pub home: &'a Path,
    /// The environment variables of the user, each with its name and value.
    pub variables: &'a [(Vec<u8>, Vec<u8>)],
    /// The longest that git may take. It must be above zero.
    pub limit: Duration,
}

/// The settings that could be read, by their names, such as `user.email`.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Yours {
    pub settings: BTreeMap<Vec<u8>, Vec<u8>>,
    /// Says which files may not be read, when there are any. It holds the paths as their bytes are.
    pub unread: Option<Vec<u8>>,
}

impl Yours {
    /// Returns the content of a file of settings, from which git reads the same names and values.
    /// Each setting must be one of a user, an author or a committer.
    pub fn as_file(&self) -> Vec<u8> {
        let mut content = Vec::new();
        for (name, value) in &self.settings {
            let at = name.iter().position(|&byte| byte == b'.');
            let (section, key) = name.split_at(at.unwrap_or(name.len()));
            content.extend([b"[", section, b"]\n\t", &key[1..], b" = \""].concat());
            for &byte in value {
                match byte {
                    b'\\' => content.extend(b"\\\\"),
                    b'"' => content.extend(b"\\\""),
                    b'\n' => content.extend(b"\\n"),
                    b'\t' => content.extend(b"\\t"),
                    0x08 => content.extend(b"\\b"),
                    _ => content.push(byte),
                }
            }
            content.extend(b"\"\n");
        }
        content
    }
}

impl Reader<'_> {
    /// Returns those of your settings for user, author and committer that are set, as they count in `folder`,
    /// which must be looked up. What the repository there sets itself is not among them.
    /// The words of a refusal hold the bytes of paths as they are, so it is not safe to print.
    pub fn read(&self, folder: &Path) -> Result<Yours, Vec<u8>> {
        let mut yours = self.read_matching(folder, NAMES)?;
        yours.settings.retain(|_, value| !value.is_empty());
        Ok(yours)
    }

    /// Returns the full path of your own ignore file as it counts in `folder`, which must be looked up.
    /// The file need not exist, and there is none when you have turned it off.
    /// What the repository there sets itself does not count.
    /// The words of a refusal are not safe to print.
    pub fn ignore_file(&self, folder: &Path) -> Result<Option<PathBuf>, Vec<u8>> {
        let mut yours = self.read_matching(folder, IGNORE_PATTERN)?;
        if let Some(unread) = yours.unread {
            return Err(unread);
        }
        let home = self.home.as_os_str().as_bytes();
        let Some(path) = yours.settings.remove(IGNORE_SETTING) else {
            return Ok(Some(under(&self.config_folder(), b"git/ignore")));
        };
        if let Some(in_home) = path.strip_prefix(b"~/") {
            return Ok(Some(under(home, in_home)));
        }
        if path.is_empty() {
            return Ok(None);
        }
        if path.starts_with(b"/") {
            return Ok(Some(as_path(&path).to_path_buf()));
        }
        let top = around(folder).and_then(|checkout| checkout.folder);
        let start = top.as_deref().unwrap_or(folder);
        Ok(Some(under(start.as_os_str().as_bytes(), &path)))
    }

    /// Returns the content of your own ignore file as it counts in `folder`, which must be looked up,
    /// and nothing when none counts. It refuses a file that is reached through a link
    /// which an agent could have made in a tent with the list.
    /// The words of a refusal are not safe to print.
    pub fn read_ignore_file(&self, folder: &Path, list: &List) -> Result<Option<Vec<u8>>, Vec<u8>> {
        let Some(path) = self.ignore_file(folder)? else {
            return Ok(None);
        };
        let found = look_up(&path).map_err(|error| failure("look up", &path, error))?;
        if !found.exists {
            return Ok(None);
        }
        for link in &found.links {
            if list.open_for_writing(&link.path).is_some() {
                return Err([
                    b"your ignore file ".as_slice(),
                    path.as_os_str().as_bytes(),
                    b" is reached through the link ",
                    &link.path,
                    b", which an agent can change",
                ]
                .concat());
            }
        }
        match read_ordinary_file(&found.path) {
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(None),
            Err(error) => Err(failure(
                "your ignore file cannot be used: read",
                as_path(&found.path),
                error,
            )),
            Ok(content) => Ok(content),
        }
    }

    /// Returns the names of the filters that your settings or those of the machine describe,
    /// as they count in `folder`, which must be looked up. It starts none of them.
    /// It refuses settings that include a file by `hasconfig`, since what such a file describes is not read.
    /// The words of a refusal are not safe to print.
    pub fn filters(&self, folder: &Path) -> Result<BTreeSet<Vec<u8>>, Vec<u8>> {
        let yours = self.read_matching(folder, FILTER_PATTERN)?;
        if let Some(unread) = yours.unread {
            return Err(unread);
        }
        let mut described = yours.settings;
        let mut git = Command::new(self.git);
        git.args(["config", "--system", "--includes", "--null"])
            .args(["--get-regexp", FILTER_PATTERN])
            .current_dir("/")
            .env_clear()
            .env("HOME", self.home);
        if let Some(file) = self.variable(SYSTEM_SETTINGS.as_bytes()) {
            git.env(SYSTEM_SETTINGS, OsStr::from_bytes(file));
        }
        let failed = |why: String| format!("git could not read the settings of the machine: {why}");
        let ended = run_until(git, Instant::now() + self.limit);
        let Some((status, printed)) = ended.map_err(|error| failed(error.to_string()))? else {
            return Err(failed(format!("it had not ended after {:?}", self.limit)).into_bytes());
        };
        if status.code() != Some(NONE_FOUND)
            && let Some(why) = how_it_ended(status)
        {
            return Err(failed(why.to_string()).into_bytes());
        }
        add(&mut described, &printed);
        if described
            .keys()
            .any(|name| name.starts_with(INCLUDE_BY_CONFIG))
        {
            return Err(b"your settings or the machine's include a file by hasconfig".to_vec());
        }
        let names = described
            .keys()
            .filter_map(|name| cut_name(name, FILTER_PREFIX));
        Ok(names.map(|(filter, _)| filter.to_vec()).collect())
    }

    /// Returns your settings whose names match the pattern, as they count in the folder, empty ones too.
    fn read_matching(&self, folder: &Path, pattern: &str) -> Result<Yours, Vec<u8>> {
        let mut environment: Vec<(&str, &[u8])> = vec![
            ("HOME", self.home.as_os_str().as_bytes()),
            ("GIT_CONFIG_NOSYSTEM", b"1"),
            ("GIT_CONFIG_GLOBAL", b"/dev/null"),
        ];
        let checkout = around(folder);
        let place = checkout
            .as_ref()
            .map_or(folder, |checkout| checkout.git_folder.as_path());
        if let Some(checkout) = &checkout {
            if let Err(mut words) = checkout.check_files() {
                words.extend_from_slice(b": look at the git folder ");
                words.extend_from_slice(place.as_os_str().as_bytes());
                return Err(words);
            }
            environment.push(("GIT_DIR", checkout.git_folder.as_os_str().as_bytes()));
        }
        let deadline = Instant::now() + self.limit;
        let mut yours = Yours::default();
        for file in self.files(folder) {
            match access(&file, Access::READ_OK) {
                Err(Errno::NOENT) => continue,
                // Git ends for a file it may not read as it does for one without settings.
                Err(error @ (Errno::ACCESS | Errno::PERM)) => {
                    let words = [
                        file.as_os_str().as_bytes(),
                        format!(" cannot be read: {}", io::Error::from(error)).as_bytes(),
                    ]
                    .concat();
                    let unread = yours.unread.take();
                    yours.unread = Some(match unread {
                        Some(before) => [before, words].join(&b'\n'),
                        None => words,
                    });
                    continue;
                }
                _ => {}
            }
            let look_at = |start: &[u8], after: String| {
                [
                    start,
                    file.as_os_str().as_bytes(),
                    after.as_bytes(),
                    b": look at that file and at ",
                    place.as_os_str().as_bytes(),
                ]
                .concat()
            };
            let mut git = Command::new(self.git);
            git.args(["config", "--file"])
                .arg(&file)
                .args(["--includes", "--null", "--get-regexp", pattern])
                // Outside a repository, git would look for one from the folder it starts in.
                .current_dir("/")
                .env_clear();
            for &(name, value) in &environment {
                git.env(name, OsStr::from_bytes(value));
            }
            let failed = |error: io::Error| look_at(b"git could not read ", format!(": {error}"));
            let Some((status, printed)) = run_until(git, deadline).map_err(failed)? else {
                return Err([
                    b"git had not read ".as_slice(),
                    file.as_os_str().as_bytes(),
                    format!(" after {:?}: look at that file and at ", self.limit).as_bytes(),
                    place.as_os_str().as_bytes(),
                ]
                .concat());
            };
            if status.code() != Some(NONE_FOUND)
                && let Some(why) = how_it_ended(status)
            {
                return Err(look_at(b"git could not read ", format!(": {why}")));
            }
            add(&mut yours.settings, &printed);
        }
        Ok(yours)
    }

    /// Returns the paths of the files that hold your own settings, with the one that wins last.
    /// They need not exist. A relative path in the variable for them starts in the folder.
    fn files(&self, folder: &Path) -> Vec<PathBuf> {
        let home = self.home.as_os_str().as_bytes();
        match self.variable(b"GIT_CONFIG_GLOBAL") {
            Some(b"") => Vec::new(),
            Some(file) if file.starts_with(b"/") => vec![as_path(file).to_path_buf()],
            Some(file) => vec![under(folder.as_os_str().as_bytes(), file)],
            None => vec![
                under(&self.config_folder(), b"git/config"),
                under(home, b".gitconfig"),
            ],
        }
    }

    /// Returns the path of the folder that holds the settings of your programs.
    fn config_folder(&self) -> Vec<u8> {
        match self.variable(b"XDG_CONFIG_HOME") {
            Some(folder) if !folder.is_empty() => folder.to_vec(),
            _ => [self.home.as_os_str().as_bytes(), b".config"].join(&b'/'),
        }
    }

    /// Returns the value that the variable has, when it is set.
    fn variable(&self, name: &[u8]) -> Option<&[u8]> {
        let mut variables = self.variables.iter();
        variables
            .find(|(one, _)| one == name)
            .map(|(_, value)| value.as_slice())
    }
}

/// Returns the clean path of what lies under the folder by the name.
fn under(folder: &[u8], name: &[u8]) -> PathBuf {
    clean(&[folder, name].join(&b'/'))
}

/// Runs the command and returns how it ended and what it wrote, and nothing when it had not ended at the deadline.
/// It is then killed.
fn run_until(mut command: Command, deadline: Instant) -> io::Result<Option<(ExitStatus, Vec<u8>)>> {
    let mut child = command
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()?;
    let pipe = child.stdout.take().expect("the output was asked for");
    let mut running = Running::new(child)?;
    let mut output = Output::new(OwnedFd::from(pipe), MOST_ANSWERED)?;
    let ends = Ends {
        deadline: Some(deadline),
        ..Ends::default()
    };
    loop {
        let others = [(running.held(), PollFlags::IN)];
        let wake = wait(None, &mut [&mut output], &others, &ends, None)?;
        if wake.ready[0] {
            break;
        }
        if wake.has_ended {
            return Ok(None);
        }
    }
    output.drain();
    Ok(Some((running.wait()?, output.kept)))
}

/// Takes in what git printed: each setting ends with a zero byte, and has a line break between name and value.
fn add(settings: &mut BTreeMap<Vec<u8>, Vec<u8>>, printed: &[u8]) {
    for one in printed.split(|&byte| byte == 0) {
        if let Some(at) = one.iter().position(|&byte| byte == b'\n') {
            settings.insert(one[..at].to_vec(), one[at + 1..].to_vec());
        }
    }
}
