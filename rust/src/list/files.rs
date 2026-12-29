//! The small files that tenter writes in a tent, so that a tent has a user, a host and what the agent must know.

use std::borrow::Cow;

use super::{Bytes, List, User};

/// Where the certificates that a variable under `trust` leads to lie in the tent.
pub const CERTIFICATES_FILE: &str = "/run/tenter/certificates.pem";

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
        ];
        let given = given.into_iter().filter_map(|(path, content)| {
            let content = content.as_ref().map(Bytes::as_bytes)?;
            Some((path, Cow::Borrowed(content)))
        });
        let files = always.into_iter().chain(given);
        files
            .map(|(path, content)| File { path, content })
            .collect()
    }
}
