//! The messages between the camp daemon and a process that helps it, each one JSON object on a line.
//! Bytes are base64, every field is written, and a field that is unknown, missing or there twice is refused.

use serde::de::IgnoredAny;
use serde::{Deserialize, Serialize};

use crate::finished;
use crate::list::{Bytes, FullPath, Object, Text, nullable};

/// The version of the messages.
pub(super) const VERSION: u64 = 1;

/// The version of the first message, whose rest can have any form when it is another one than this program's.
#[derive(Deserialize)]
pub(super) struct Version {
    pub version: u64,
}

/// The first message of the daemon.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(super) struct First {
    #[serde(rename = "version")]
    _version: IgnoredAny,
    /// Each variable as `NAME=value`.
    pub environment: Vec<Text>,
}

/// The answer to the first message.
#[derive(Serialize)]
pub(super) struct Answer {
    pub version: u64,
    /// Why the helper is not ready.
    pub refusal: Option<Bytes>,
}

/// What the daemon asks of a helper after the first message.
#[derive(Deserialize)]
#[serde(tag = "message", rename_all = "kebab-case", deny_unknown_fields)]
pub(crate) enum FromDaemon {
    /// Serve the tent, which has the finished list.
    Serve {
        tent: Text,
        socket_folder: FullPath,
        bwrap: FullPath,
        /// The real git, when the machine has one.
        #[serde(deserialize_with = "nullable")]
        git: Option<FullPath>,
        list: Box<Object<finished::List>>,
    },
    /// The tent has ended.
    Forget { tent: Text },
}

/// What a helper says after its answer.
#[derive(Serialize)]
#[serde(tag = "message", rename_all = "kebab-case")]
pub(super) enum ToDaemon<'a> {
    Serves {
        tent: &'a Text,
        /// Why the helper does not listen for the tent.
        refusal: Option<Bytes>,
    },
    Report {
        text: Bytes,
    },
}
