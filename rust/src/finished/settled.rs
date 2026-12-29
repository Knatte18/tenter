//! The settled logins of a camp, in the one form that their file has, which `docs/design/rust.md` describes.

use serde::Deserialize;
use serde::de::Error;

use super::WrittenLogin;
use crate::list::{Object, objects};

/// The only version of the form that is taken.
const VERSION: u64 = 2;

/// The settled logins as they are written.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Form {
    version: u64,
    #[serde(deserialize_with = "objects")]
    logins: Vec<WrittenLogin>,
}

/// Returns the settled logins that the content of their file holds. An empty file holds none.
pub fn read_settled(content: &[u8]) -> serde_json::Result<Vec<WrittenLogin>> {
    if content.is_empty() {
        return Ok(Vec::new());
    }
    let Object(Form { version, logins }) = serde_json::from_slice(content)?;
    if version != VERSION {
        let reason = format!("the settled logins have version {version} and not {VERSION}");
        return Err(serde_json::Error::custom(reason));
    }
    Ok(logins)
}
