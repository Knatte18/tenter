//! Does `tenter show`, which prints the finished list of a tent that starts in the current folder.

use std::collections::BTreeSet;
use std::ffi::OsStr;
use std::io::{self, Write};
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::path::Path;

use super::init::current_folder;
use super::output::{Output, readable};
use super::starting::{Outside, check_own_places, decider_text, list_for, list_question};
use super::{Machine, current_camp, looked_up_folder, one_path, unread, unwritten};
use crate::camp::{Camp, Camps};
use crate::decide::{PackState, ReadList, Refused, ReplacedValue, Unread};
use crate::finished::{Entry, Kind, List, OutsideCommand, Position, Repository, size_text};
use crate::list::{FullPath, Text, Variable};
use crate::look_up::{clean, explain, parent};
use crate::places::sockets_outside;
use crate::refusal::Refusal;

/// Prints the finished list of a tent without the packs in `without`, or what it says about the one path given.
pub fn show(
    camps: &Camps,
    machine: &Machine,
    path: Option<&OsStr>,
    without: Vec<Text>,
) -> Result<(), Refusal> {
    let path = path
        .map(named_path)
        .transpose()
        .map_err(|error| Refusal::because("the current folder is not known", error))?;
    let folder = looked_up_folder()?;
    let found = current_camp(camps, ": tenter up starts one")?;
    // Without a .tenter, nothing holds back another tenter.
    let _lock = found.share_records().map_err(|failure| unread(&failure))?;
    let read = read_list(machine, &found, &folder, without)?;
    let refuse = |refused: &Refused| Refusal::new(readable(&refused.words()));
    let list = read.list.as_ref().map_err(refuse)?;
    check_own_places(list).map_err(|words| Refusal::new(readable(&words)))?;
    let covered = sockets_outside(|path| {
        let around = list.decide(path).map(|place| place.kind);
        matches!(around, Some(Kind::Read | Kind::Write | Kind::Locked)) && !list.opens_sockets(path)
    })?;
    let mut printed = Printed::default();
    match path {
        Some(path) => {
            let answer = one_path::explain(list, &covered, &path)
                .map_err(|error| Refusal::new(readable(&explain(&error, &path))))?;
            printed.line(&[&answer]);
        }
        None => {
            printed.add_packs(&read);
            printed.add_addresses(list);
            printed.add_places(list, &covered);
            printed.add_facts(list, &read.replaced_values);
        }
    }
    Output::open()
        .and_then(|mut output| output.write_all(printed.0.as_bytes()))
        .map_err(|error| unwritten(&error))
}

/// Returns the full path that the argument names. It is cleaned, unless it holds a `..`:
/// one after a link leads elsewhere than the same one taken from the text.
fn named_path(argument: &OsStr) -> io::Result<Vec<u8>> {
    let argument = argument.as_bytes();
    let full = if argument.starts_with(b"/") {
        argument.to_vec()
    } else {
        let current = current_folder()?.into_os_string().into_vec();
        [&current, b"/".as_slice(), argument].concat()
    };
    if argument
        .split(|&byte| byte == b'/')
        .any(|name| name == b"..")
    {
        return Ok(full);
    }
    Ok(clean(&full).into_os_string().into_vec())
}

/// Returns what the policy of the camp and its packs, but for those in `without`, give for a tent
/// that starts in the folder. It changes nothing on the disk.
pub fn read_list(
    machine: &Machine,
    found: &Camp,
    folder: &Path,
    without: Vec<Text>,
) -> Result<ReadList, Refusal> {
    let mut question = list_question(
        machine,
        &Outside::find(),
        &found.tenter_folder,
        &found.path,
        folder.as_os_str().as_bytes(),
    )?;
    question.without = without;
    list_for(&question).map_err(|unread| match unread {
        Unread::Refused(reason) => Refusal::new(readable(&reason.words())),
        Unread::Unready { .. } => {
            Refusal::new("the copying of a pack was cut off: run tenter up to finish it")
        }
    })
}

/// Returns which line would open the socket at the path in the tent of the list, or that no line would.
pub fn opens_socket(list: &List, path: &[u8]) -> Vec<u8> {
    let folder = parent(path);
    if is_locked_folder(list, folder) {
        return b"no line that names its folder opens it, since tenter locks the folder".to_vec();
    }
    [b"sockets: [", folder, b"] would open it"].concat()
}

/// Reports whether the list locks the folder by a protected name, or as a git folder that a `.git` file or link leads to.
fn is_locked_folder(list: &List, folder: &[u8]) -> bool {
    let is_writable = list
        .decide(folder)
        .is_some_and(|around| around.kind == Kind::Write);
    let mut protected = list.protected_names.iter();
    if !is_writable && protected.any(|name| name.as_bytes() == folder) {
        return true;
    }
    // A repository of its own, or a submodule, has its files checked out and is its own common folder.
    list.repositories.iter().any(|one| {
        one.common_folder.as_bytes() == folder
            && (one.git_folder.as_bytes() != folder || one.folder.is_none())
    })
}

/// Returns the words for what a tent does with a place of the kind.
fn kind_text(kind: Kind) -> &'static str {
    match kind {
        Kind::Read => "read",
        Kind::Write => "read and change",
        Kind::ClosedFolder => "closed folder",
        Kind::ClosedFile => "closed file",
        Kind::Locked => "locked, read only",
        Kind::Link => "link",
        Kind::PutIn => "file put in",
        Kind::EmptyFolder => "empty folder",
        Kind::Sockets => "read, and sockets",
    }
}

/// Lines to print, each of which is safe to print.
#[derive(Default)]
struct Printed(String);

impl Printed {
    /// Adds one line, which is the parts put together.
    fn line(&mut self, parts: &[&[u8]]) {
        self.0.push_str(&readable(&parts.concat()));
        self.0.push('\n');
    }

    /// Adds a title, and below it a line for each of the items.
    fn section(&mut self, title: &str, items: impl IntoIterator<Item = Vec<u8>>) {
        self.line(&[title.as_bytes(), b":"]);
        for item in items {
            self.line(&[b"  ", &item]);
        }
    }

    /// Adds the packs in use, and which of them are not as some version of tenter shipped them.
    fn add_packs(&mut self, read: &ReadList) {
        let items = read.packs.iter().map(|pack| {
            let state: &[u8] = match pack.state {
                PackState::AsShipped => b"  (as tenter shipped it)",
                PackState::NotCopied => b"  (not copied yet)",
                PackState::Changed => b"  (not one that this tenter has shipped)",
            };
            [pack.name.as_bytes(), state].concat()
        });
        self.section("packs", items);
    }

    /// Adds the addresses that the list opens, those with a login first.
    fn add_addresses(&mut self, list: &List) {
        let (with_login, without): (Vec<&Entry>, Vec<&Entry>) =
            list.entries.iter().partition(|entry| entry.login.is_some());
        let entries = with_login.into_iter().chain(without);
        self.section("addresses with rules", entries.flat_map(entry_lines));
        let every = list
            .every_address
            .then(|| b"every address on the internet".to_vec());
        let addresses = list
            .network
            .iter()
            .map(|open| with_decider(&address_text(&open.host, open.port), open.decider.as_ref()));
        self.section("open addresses", every.into_iter().chain(addresses));
    }

    /// Adds the places of the list, and the sockets in `covered`, which a tent with the list would cover.
    fn add_places(&mut self, list: &List, covered: &BTreeSet<Vec<u8>>) {
        let places = list.places.iter().map(|place| {
            let kind = format!("{:<17}  ", kind_text(place.kind));
            let mut text = [kind.as_bytes(), place.path.as_bytes()].concat();
            if let Some(target) = &place.target {
                text.extend([b" -> ", target.as_bytes()].concat());
            }
            with_decider(&text, place.decider.as_ref())
        });
        self.section(&format!("{} places", list.places.len()), places);
        let caches = list.caches.iter().map(|cache| cache.as_bytes().to_vec());
        self.section(
            "caches, which are not searched for the names tenter protects",
            caches,
        );
        let sockets = covered.iter().map(|path| {
            let opens = opens_socket(list, path);
            [path, b"  (".as_slice(), &opens, b")"].concat()
        });
        self.section("covered sockets", sockets);
        let folders = list.folders_to_make.iter();
        let folders = folders.map(|made| with_decider(made.path.as_bytes(), made.decider.as_ref()));
        self.section("folders to make before the tent", folders);
        let files = list.files_to_make.iter();
        let files = files.map(|made| with_decider(made.path.as_bytes(), made.decider.as_ref()));
        self.section("empty files to make before the tent", files);
    }

    /// Adds what the list tells beside what it opens, and which variables have a value in place of one in `replaced`.
    fn add_facts(&mut self, list: &List, replaced: &[ReplacedValue]) {
        let of_texts = |texts: &[Text]| -> Vec<Vec<u8>> {
            texts.iter().map(|text| text.as_bytes().to_vec()).collect()
        };
        let skipped = list.skipped.iter().map(|line| {
            let written = [line.key.as_bytes(), b": ", line.text.as_bytes()].concat();
            let written = with_decider(&written, line.position.as_ref());
            [&written, b": ".as_slice(), line.reason.as_bytes()].concat()
        });
        self.section("skipped", skipped);
        let memory = list.memory.as_ref().map_or_else(
            || b"no limit".to_vec(),
            |limit| {
                let most = format!("at most {} for each tent", size_text(limit.bytes()));
                with_decider(most.as_bytes(), limit.decider.as_ref())
            },
        );
        self.section("memory", [memory]);
        self.section(
            "repositories",
            list.repositories.iter().map(repository_line),
        );
        let programs = list.programs.iter().map(|listed| {
            let parts = [listed.name.as_bytes(), b"  ", listed.path.as_bytes()];
            parts.concat()
        });
        self.section("programs", programs);
        let git_title = if list.has_own_git_doorman() {
            "git commands that go to your own doorman, which tenter does not check"
        } else {
            "commands of the git door"
        };
        let git_commands = if list.git_commands.is_empty() {
            vec![why_no_git_command(list).to_vec()]
        } else {
            of_texts(&list.git_commands)
        };
        self.section(git_title, git_commands);
        self.section(
            "commands that run outside, with all your rights",
            list.outside
                .iter()
                .map(|command| outside_line(command, list)),
        );
        self.section("warnings", of_texts(&list.warnings));
        self.section("notes", of_texts(&list.notes));
        let variables = list.environment.iter();
        self.section(
            "variables",
            variables.map(|variable| variable_line(variable, replaced)),
        );
        let search_path = list.search_path.iter();
        let search_path = search_path.map(|folder| folder.as_bytes().to_vec());
        self.section("folders of PATH", search_path);
        self.section("starts in", [list.start_folder.as_bytes().to_vec()]);
    }
}

/// Returns the line for a tent with the list, which has no command of git that changes a locked repository.
fn why_no_git_command(list: &List) -> &'static [u8] {
    if list.holds_git() {
        b"none: git only reads where .git is locked, unless the policy has the pack git and a line such as git: [add, commit]"
    } else {
        b"none: the tent has no git"
    }
}

/// Returns the line about a command of the list that runs outside, with the program in the tent that its name hides.
fn outside_line(command: &OutsideCommand, list: &List) -> Vec<u8> {
    let program = command.program.as_ref();
    let program = program.map_or(b"not found".as_slice(), FullPath::as_bytes);
    let arguments: &[u8] = if command.takes_arguments {
        b", with any arguments"
    } else {
        b""
    };
    let parts: [&[u8]; 9] = [
        command.name.as_bytes(),
        b": ",
        &command.line(),
        arguments,
        b"  (",
        program,
        b", ",
        command.file.as_bytes(),
        b")",
    ];
    let mut line = parts.concat();
    if let Some(hidden) = list.program_hidden_by(command) {
        line.extend(b", in the place of the tent's own ");
        line.extend(hidden.as_os_str().as_bytes());
    }
    line
}

/// Returns the line about a variable. When its value takes the place of some in `replaced`,
/// it names the line of the policy that gives it, and those of the packs.
fn variable_line(variable: &Variable, replaced: &[ReplacedValue]) -> Vec<u8> {
    let mut line = [variable.name.as_bytes(), b"=", variable.value.as_bytes()].concat();
    let mut replaced = replaced.iter().filter(|one| one.name == variable.name);
    if let Some(first) = replaced.next() {
        line.extend(b"  (");
        line.extend(decider_text(Some(&first.by)));
        line.extend(b", in place of ");
        line.extend(decider_text(Some(&first.of_pack)));
        for other in replaced {
            line.extend(b" and ");
            line.extend(decider_text(Some(&other.of_pack)));
        }
        line.push(b')');
    }
    line
}

/// Returns the text with the line that decided it.
fn with_decider(text: &[u8], decider: Option<&Position>) -> Vec<u8> {
    [text, b"  (", &decider_text(decider), b")"].concat()
}

/// Returns the host with its port.
fn address_text(host: &Text, port: u16) -> Vec<u8> {
    [host.as_bytes(), format!(":{port}").as_bytes()].concat()
}

/// Returns the lines about an address with rules. All but the first stand further in.
fn entry_lines(entry: &Entry) -> Vec<Vec<u8>> {
    let empty = b"".as_slice();
    let (way, variable) = match (&entry.trust, &entry.variable) {
        (Some(trust), _) => ("  with the certificates in ", trust.as_bytes()),
        (None, variable) => (
            "  through ",
            variable.as_ref().map_or(empty, Text::as_bytes),
        ),
    };
    let address = [
        &address_text(&entry.host, entry.port),
        way.as_bytes(),
        variable,
    ]
    .concat();
    let mut lines = vec![with_decider(&address, entry.decider.as_ref())];
    if let Some(login) = &entry.login {
        lines.push(
            [
                b"  login: ",
                joined(&login.key, b".").as_slice(),
                b" of ",
                login.file.as_bytes(),
                b", in the header ",
                login.header.as_bytes(),
            ]
            .concat(),
        );
        for added in &login.adds {
            lines.push(
                [
                    b"  adds: ",
                    joined(&added.field, b".").as_slice(),
                    b" of the same file, in the header ",
                    added.name.as_bytes(),
                ]
                .concat(),
            );
        }
        if let Some(expires) = &login.expires {
            let expires = joined(expires, b".");
            lines.push([b"  expires: ", expires.as_slice(), b" of the same file"].concat());
        }
        if let Some(renew) = &login.renew {
            lines.push([b"  renew: ", joined(renew, b" ").as_slice()].concat());
        }
    }
    let allowed = entry.allow.iter().map(|request| {
        let (method, path) = (request.method.as_bytes(), request.path.as_bytes());
        [b"  allow: ", method, b" ", path].concat()
    });
    lines.extend(allowed);
    lines
}

/// Returns the texts as one, with the sign between them.
fn joined(texts: &[Text], sign: &[u8]) -> Vec<u8> {
    let texts: Vec<&[u8]> = texts.iter().map(Text::as_bytes).collect();
    texts.join(sign)
}

/// Returns the line about a repository.
fn repository_line(repository: &Repository) -> Vec<u8> {
    let folder = repository.folder.as_ref();
    let (git, common) = (&repository.git_folder, &repository.common_folder);
    let mut line = [
        folder.map_or(b"".as_slice(), FullPath::as_bytes),
        b"  (git folder ",
        git.as_bytes(),
    ]
    .concat();
    if common.as_bytes() != git.as_bytes() {
        line.extend([b", common folder ", common.as_bytes()].concat());
    }
    line.push(b')');
    line
}
