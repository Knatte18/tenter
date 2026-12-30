//! Finds the name of the user who runs tenter.

use std::env;
use std::fs;
use std::os::unix::ffi::OsStringExt;

use crate::list::Text;
use crate::refusal::Refusal;

/// The file that names the users of the machine.
const USERS_FILE: &str = "/etc/passwd";

/// Returns the name of the user with the number.
pub fn name_of(number: u32) -> Result<Text, Refusal> {
    let users =
        fs::read(USERS_FILE).map_err(|error| Refusal::because(USERS_FILE, error.to_string()))?;
    let wanted = number.to_string();
    let named = users.split(|&byte| byte == b'\n').find_map(|line| {
        let mut fields = line.split(|&byte| byte == b':');
        let name = fields.next()?;
        (fields.nth(1)? == wanted.as_bytes()).then(|| name.to_vec())
    });
    // A user from a directory service has no line in the file.
    let name = named.or_else(|| {
        let name = env::var_os("USER")?.into_vec();
        let is_name = !name.is_empty() && !name.iter().any(|byte| b":/\n".contains(byte));
        is_name.then_some(name)
    });
    name.and_then(Text::new).ok_or_else(|| {
        Refusal::new(format!(
            "user number {number} has no name in {USERS_FILE}, and USER does not hold one"
        ))
    })
}
