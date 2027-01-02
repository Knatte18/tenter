//! Reads the names and addresses that your own git settings give to commits in a repository, your ignore file,
//! how your git reaches another machine, and which filters are described outside the repository. It runs the real git for that, outside the tents, and in a git folder that an agent may have made.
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

/// The variable that turns the settings of the whole machine off.
const NO_SYSTEM_SETTINGS: &[u8] = b"GIT_CONFIG_NOSYSTEM";

/// Matches the settings that say how git reaches another machine, and where it finds the login there,
/// and the lines that include a file, which can bring in any of them.
const REACHING_PATTERN: &str = concat!(
    r"^(credential\..*|http\..*|url\..*\.(insteadof|pushinsteadof)",
    r"|core\.(sshcommand|gitproxy)|ssh\.variant|include\.path|includeif\..*\.path)$"
);

/// The exit code of a git that found no setting.
pub(super) const NONE_FOUND: i32 = 1;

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

/// One setting of how git reaches another machine, or one that includes a file of settings.
#[derive(Debug, PartialEq, Eq)]
pub struct Reaching {
    /// The full path of the file, of yours or of the machine, that it stands in.
    pub file: PathBuf,
    pub name: Vec<u8>,
    pub value: Vec<u8>,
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
        let mut git = self.machine_config(folder);
        git.args(["--get-regexp", FILTER_PATTERN]);
        described.extend(with_values(settings_in(&self.run_machine_config(git)?)));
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

    /// Returns the settings of the machine and of yours about how git reaches another machine and finds the login
    /// there, and those that include a file, as they count in `folder`, which must be looked up.
    /// They stand in the order that git reads them, and one name can have several values.
    /// What the repository there sets itself is not among them.
    /// The words of a refusal are not safe to print.
    pub fn for_reaching_others(&self, folder: &Path) -> Result<Vec<Reaching>, Vec<u8>> {
        let (yours, unread) = self.read_in_order(folder, REACHING_PATTERN)?;
        if let Some(unread) = unread {
            return Err(unread);
        }
        // Read after yours, which refuses a git folder whose files git must not open.
        let machine = self.reaching_of_machine(folder)?;
        // A setting without a value is one that is turned on.
        let settings = machine.into_iter().chain(yours);
        Ok(settings
            .map(|(file, (name, value))| Reaching {
                file,
                name,
                value: value.unwrap_or_else(|| b"true".to_vec()),
            })
            .collect())
    }

    /// Returns the settings of the machine about reaching another one, as they count in the folder,
    /// each with its file. There are none when you have turned them off.
    fn reaching_of_machine(&self, folder: &Path) -> Result<Vec<(PathBuf, Setting)>, Vec<u8>> {
        // Git reads them when asked for by name, also where the variable turns them off.
        if self.variable(NO_SYSTEM_SETTINGS).is_some_and(is_true) {
            return Ok(Vec::new());
        }
        let mut git = self.machine_config(folder);
        git.args(["--show-origin", "--get-regexp", REACHING_PATTERN]);
        if let Some(checkout) = around(folder) {
            git.env("GIT_DIR", checkout.git_folder);
        }
        Ok(settings_with_files(&self.run_machine_config(git)?).collect())
    }

    /// Returns a git that reads the settings of the machine, with what they include.
    /// It still needs to be told what to look for. A relative path in the variable for them starts in the folder.
    fn machine_config(&self, folder: &Path) -> Command {
        let mut git = Command::new(self.git);
        git.args(["config", "--system", "--includes", "--null"])
            .current_dir("/")
            .env_clear()
            .env("HOME", self.home);
        match self.variable(SYSTEM_SETTINGS.as_bytes()) {
            Some(file) if !file.is_empty() && !file.starts_with(b"/") => {
                git.env(SYSTEM_SETTINGS, under(folder.as_os_str().as_bytes(), file));
            }
            Some(file) => {
                git.env(SYSTEM_SETTINGS, OsStr::from_bytes(file));
            }
            None => {}
        }
        git
    }

    /// Returns what such a git printed, which is nothing when it found no setting.
    fn run_machine_config(&self, git: Command) -> Result<Vec<u8>, Vec<u8>> {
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
        Ok(printed)
    }

    /// Returns your settings whose names match the pattern, as they count in the folder, empty ones too.
    fn read_matching(&self, folder: &Path, pattern: &str) -> Result<Yours, Vec<u8>> {
        let (settings, unread) = self.read_in_order(folder, pattern)?;
        let settings = settings.into_iter().map(|(_, setting)| setting);
        Ok(Yours {
            settings: with_values(settings).collect(),
            unread,
        })
    }

    /// Returns your settings whose names match the pattern, as they count in the folder, with the one that wins last.
    /// Beside them it says which files may not be read, when there are any.
    fn read_in_order(&self, folder: &Path, pattern: &str) -> Result<InOrder, Vec<u8>> {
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
        let mut settings = Vec::new();
        let mut unread: Option<Vec<u8>> = None;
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
                    unread = Some(match unread {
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
                .args(["--includes", "--null", "--show-origin"])
                .args(["--get-regexp", pattern])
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
            settings.extend(settings_with_files(&printed));
        }
        Ok((settings, unread))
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
    pub(super) fn variable(&self, name: &[u8]) -> Option<&[u8]> {
        let mut variables = self.variables.iter();
        variables
            .find(|(one, _)| one == name)
            .map(|(_, value)| value.as_slice())
    }
}

/// Reports whether git takes the value of a variable as a yes. A value that git refuses counts as one.
fn is_true(value: &[u8]) -> bool {
    let value = value.to_ascii_lowercase();
    !matches!(value.as_slice(), b"" | b"false" | b"no" | b"off" | b"0")
}

/// Returns the clean path of what lies under the folder by the name.
fn under(folder: &[u8], name: &[u8]) -> PathBuf {
    clean(&[folder, name].join(&b'/'))
}

/// Runs the command and returns how it ended and what it wrote, and nothing when it had not ended at the deadline.
/// It is then killed.
pub(super) fn run_until(
    mut command: Command,
    deadline: Instant,
) -> io::Result<Option<(ExitStatus, Vec<u8>)>> {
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

/// The name of a setting, and its value when it has one.
type Setting = (Vec<u8>, Option<Vec<u8>>);

/// Settings in the order that git reads them, each with the file that it stands in,
/// and which files may not be read, when there are any.
type InOrder = (Vec<(PathBuf, Setting)>, Option<Vec<u8>>);

/// Returns the settings that git printed: each ends with a zero byte, and has a line break between name and value.
pub(super) fn settings_in(printed: &[u8]) -> impl Iterator<Item = Setting> {
    let settings = printed.split(|&byte| byte == 0);
    settings.filter(|one| !one.is_empty()).map(setting_of)
}

/// Returns the settings that git printed with the file of each: the file and the setting each end with a zero byte.
fn settings_with_files(printed: &[u8]) -> impl Iterator<Item = (PathBuf, Setting)> {
    let parts: Vec<&[u8]> = printed.split(|&byte| byte == 0).collect();
    let pairs = parts.as_chunks::<2>().0.to_vec().into_iter();
    pairs.map(|[origin, setting]| {
        let file = origin.strip_prefix(b"file:").unwrap_or(origin);
        (as_path(file).to_path_buf(), setting_of(setting))
    })
}

/// Returns the name and the value of one setting, as git prints it.
fn setting_of(printed: &[u8]) -> Setting {
    let mut parts = printed.splitn(2, |&byte| byte == b'\n').map(<[u8]>::to_vec);
    (parts.next().unwrap_or_default(), parts.next())
}

/// Returns those of the settings that have a value.
fn with_values(
    settings: impl IntoIterator<Item = Setting>,
) -> impl Iterator<Item = (Vec<u8>, Vec<u8>)> {
    let settings = settings.into_iter();
    settings.filter_map(|(name, value)| Some((name, value?)))
}
