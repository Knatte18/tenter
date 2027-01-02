//! The small files that tenter writes in a tent, so that a tent has a user, a host and what the agent must know.

use std::borrow::Cow;

use super::{Bytes, List, User};

/// Where the certificates that a variable under `trust` leads to lie in the tent.
pub const CERTIFICATES_FILE: &str = "/run/tenter/certificates.pem";

/// Where a tent that holds git has the words for what the git door takes, one in each line.
pub const GIT_COMMANDS_FILE: &str = "/run/tenter/git-commands";

/// Where a tent that holds git has an empty file when a doorman of the user's own takes what the git door does.
pub const OWN_GIT_DOORMAN_FILE: &str = "/run/tenter/own-git-filter";

/// Where a tent has an empty file when it has commands that run outside.
pub const HAS_OUTSIDE_COMMANDS_FILE: &str = "/run/tenter/has-outside-commands";

/// Where a tent or a git room has an ignore file for git with the lines of the user's own, when there is one.
pub const IGNORE_FILE: &str = "/run/tenter/ignore";

/// The names that a tent knows without asking anyone.
const HOSTS: &[u8] = b"127.0.0.1 localhost\n::1 localhost\n";

/// A small file that tenter writes in the tent, and that nobody can change there.
pub struct File<'a> {
    pub path: &'static str,
    pub content: Cow<'a, [u8]>,
}

impl List {
    /// Returns the small files of the tent. No two have the same path.
    pub fn files(&self) -> Vec<File<'_>> {
        let User {
            name,
            number,
            group,
            home,
        } = &self.user;
        let name = name.as_bytes();
        let numbers = format!(":x:{number}:{group}::");
        let user = [name, numbers.as_bytes(), home.as_bytes(), b":/bin/sh\n"].concat();
        let own_group = [name, format!(":x:{group}:\n").as_bytes()].concat();
        let always = [
            ("/etc/passwd", Cow::Owned(user)),
            ("/etc/group", Cow::Owned(own_group)),
            ("/etc/hosts", Cow::Borrowed(HOSTS)),
            ("/etc/tenter", Cow::Borrowed(self.explanation.as_bytes())),
        ];
        let given = [
            (CERTIFICATES_FILE, &self.certificates),
            ("/etc/gitconfig", &self.git_settings),
            (IGNORE_FILE, &self.git_ignored),
        ];
        let given = given.into_iter().filter_map(|(path, content)| {
            let content = content.as_ref().map(Bytes::as_bytes)?;
            Some((path, Cow::Borrowed(content)))
        });
        let git_commands = self.git.is_some().then(|| {
            let words = self.finished.git_commands.iter();
            let lines: Vec<u8> = words
                .flat_map(|word| [word.as_bytes(), b"\n"].concat())
                .collect();
            (GIT_COMMANDS_FILE, Cow::Owned(lines))
        });
        let has_own_doorman = self.git.is_some() && self.finished.has_own_git_doorman;
        let own_doorman =
            has_own_doorman.then_some((OWN_GIT_DOORMAN_FILE, Cow::Borrowed(&b""[..])));
        let of_git = git_commands.into_iter().chain(own_doorman);
        let has_commands = self.finished.has_outside_commands;
        let of_outside =
            has_commands.then_some((HAS_OUTSIDE_COMMANDS_FILE, Cow::Borrowed(&b""[..])));
        let files = always
            .into_iter()
            .chain(given)
            .chain(of_git)
            .chain(of_outside);
        files
            .map(|(path, content)| File { path, content })
            .collect()
    }
}
