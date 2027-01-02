//! Reads the address that a repository sends its branches to, and tells which kinds of address the door sends to.
//!
//! Only the repository's own file of settings counts, as it stands: no file that it includes,
//! and no setting that would turn the address into another.

use std::io;
use std::path::Path;
use std::process::Command;
use std::time::{Duration, Instant};

use super::your_settings::{NONE_FOUND, run_until, settings_in};
use crate::doors::door::waiting::how_it_ended;
use crate::faults::failure;
use crate::list::Text;
use crate::repositories::Checkout;

/// Matches the settings with the address of the one remote that the door pushes to.
const ADDRESS_PATTERN: &str = r"^remote\.origin\.(url|pushurl)$";

/// The setting with the address for a push alone, as git writes it.
const PUSH_SETTING: &[u8] = b"remote.origin.pushurl";

/// The ways to another machine that the door sends over, as an address begins with them.
/// Any other way starts a program that the address names, or one of a repository on this machine.
pub(super) const SCHEMES: [&str; 3] = ["http", "https", "ssh"];

/// The address that a repository sends its branches to.
pub struct Destination {
    pub address: Text,
    /// Whether the repository names it for a push alone, which `remote.origin.pushurl` does.
    pub is_push_url: bool,
}

/// Returns the address that the repository of the checkout sends to, and nothing when its settings have none.
/// `git` is the full path of the real git, which gets `longest` to read the file.
/// It refuses an address that the door does not send to. The words of a refusal are not safe to print,
/// and hold no address.
pub fn read_push_address(
    git: &Path,
    checkout: &Checkout,
    longest: Duration,
) -> Result<Option<Destination>, Vec<u8>> {
    checkout.check_files()?;
    let file = checkout.common_folder.join("config");
    let mut command = Command::new(git);
    command
        .args(["config", "--file"])
        .arg(&file)
        .args(["--no-includes", "--null", "--get-regexp", ADDRESS_PATTERN])
        // Outside a repository, git would look for one from the folder it starts in.
        .current_dir("/")
        .env_clear()
        .env("GIT_CONFIG_NOSYSTEM", "1")
        .env("GIT_CONFIG_GLOBAL", "/dev/null");
    let failed = |error: io::Error| failure("read", &file, error);
    let Some((status, printed)) = run_until(command, Instant::now() + longest).map_err(failed)?
    else {
        return Err(failed(io::ErrorKind::TimedOut.into()));
    };
    if status.code() != Some(NONE_FOUND)
        && let Some(why) = how_it_ended(status)
    {
        return Err(failed(io::Error::other(why)));
    }
    let (mut fetched, mut pushed) = (Vec::new(), Vec::new());
    for (name, value) in settings_in(&printed) {
        let addresses = if name == PUSH_SETTING {
            &mut pushed
        } else {
            &mut fetched
        };
        match value.unwrap_or_default() {
            // Git forgets those before an empty one.
            value if value.is_empty() => addresses.clear(),
            value => addresses.push(value),
        }
    }
    let is_push_url = !pushed.is_empty();
    let mut addresses = if is_push_url { pushed } else { fetched };
    let Some(address) = addresses.pop() else {
        return Ok(None);
    };
    if !addresses.is_empty() {
        return Err(b"origin has more than one address, and the git door sends to one".to_vec());
    }
    check_address(&address)?;
    // A value that git writes before a zero byte holds none.
    Ok(Text::new(address).map(|address| Destination {
        address,
        is_push_url,
    }))
}

/// Refuses an address that the door does not send to.
fn check_address(address: &[u8]) -> Result<(), String> {
    const TAKEN: &str = "the git door sends only to an address with https, http or ssh";
    if address.iter().any(u8::is_ascii_control) || address.starts_with(b"-") {
        return Err("the address of origin holds a sign that no address has".to_owned());
    }
    let scheme_end = address.windows(3).position(|part| part == b"://");
    if let Some(end) = scheme_end {
        let scheme = &address[..end];
        if !SCHEMES.iter().any(|one| one.as_bytes() == scheme) {
            return Err(format!("{TAKEN}, and that of origin has another form"));
        }
        let host = address[end + 3..].split(|&byte| byte == b'/').next();
        let host = host.unwrap_or_default();
        let login = host.iter().rposition(|&byte| byte == b'@');
        if login.is_some_and(|at| host[..at].contains(&b':')) {
            return Err(
                "the address of origin holds a password, which the tent can read: \
                 someone outside must take it out and let git find the login elsewhere"
                    .to_owned(),
            );
        }
        return Ok(());
    }
    // Without a scheme, a host ends with a colon, and a path on this machine has none before its first slash.
    let host = address.iter().position(|&byte| byte == b':');
    let path = address.iter().position(|&byte| byte == b'/');
    let has_host = host.is_some_and(|host| host > 0 && path.is_none_or(|path| host < path));
    // Git takes what stands before `::` for the name of a program only when it could be that of a scheme.
    // A host in brackets that holds `::` has a bracket there.
    let names_program = host.is_some_and(|at| {
        let mut name = address[..at].iter();
        address[at..].starts_with(b"::")
            && name.all(|&byte| byte.is_ascii_alphanumeric() || b"+-.".contains(&byte))
    });
    if !has_host || names_program {
        return Err(format!("{TAKEN}, and that of origin has another form"));
    }
    Ok(())
}
