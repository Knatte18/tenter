//! Gathers the certificates that programs in a tent trust when an entry says `trust`.

use std::fs;
use std::io::{self, ErrorKind};
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use super::output::readable;
use crate::finished::List;
use crate::refusal::Refusal;

/// The file in a camp's folder with the certificate of the camp.
const CAMP_FILE: &str = "certificate.pem";

/// Where the kinds of Linux keep the certificates that the machine trusts, all in one file.
const MACHINE_FILES: [&str; 5] = [
    "/etc/ssl/certs/ca-certificates.crt",
    "/etc/pki/tls/certs/ca-bundle.crt",
    "/etc/ssl/ca-bundle.pem",
    "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
    "/etc/ssl/cert.pem",
];

/// Returns the certificates of the machine and that of the camp with the folder given.
/// There are none when no entry of the list needs them.
pub fn certificates_for(list: &List, camp_folder: &Path) -> Result<Option<Vec<u8>>, Refusal> {
    if list.entries.iter().all(|entry| entry.trust.is_none()) {
        return Ok(None);
    }
    let file = camp_folder.join(CAMP_FILE);
    let own = fs::read(&file).map_err(|error| unread(&file, error))?;
    for file in MACHINE_FILES.map(Path::new) {
        match fs::read(file) {
            Err(error) if error.kind() == ErrorKind::NotFound => {}
            Err(error) => return Err(unread(file, error)),
            // The file of the machine need not end in a whole line.
            Ok(content) => return Ok(Some([content.as_slice(), b"\n", &own].concat())),
        }
    }
    Err(Refusal::new(
        "this machine has no file with the certificates it trusts, which an entry with trust needs: \
         install the package ca-certificates",
    ))
}

/// Returns the refusal for a file that cannot be read.
fn unread(file: &Path, error: io::Error) -> Refusal {
    Refusal::because(&readable(file.as_os_str().as_bytes()), error)
}
