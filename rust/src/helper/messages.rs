//! The messages between the camp daemon and the process that helps it, each one JSON object on a line.
//! Bytes are base64, every field is written, and a field that is unknown, missing or there twice is refused.

use serde::de::IgnoredAny;
use serde::{Deserialize, Serialize};

use crate::finished::Network;
use crate::list::{Bytes, nullable};
use crate::login::timing::Outcome;

/// The version of the messages.
pub(super) const VERSION: u64 = 2;

/// The first message of the daemon.
#[derive(Serialize)]
pub(super) struct First {
    pub version: u64,
    /// Always empty: the helper is not to know the variables that the camp was started with.
    pub environment: [Bytes; 0],
}

/// What the daemon says after the first message.
#[derive(Serialize)]
#[serde(tag = "message", rename_all = "kebab-case")]
pub(super) enum FromDaemon<'a> {
    /// Serve the tent.
    Serve {
        tent: Bytes,
        socket_folder: Bytes,
        network: &'a Network,
    },
    /// The tent has ended.
    Forget { tent: Bytes },
    /// Answers the question about a login that has the number.
    Waited { number: u64, result: Outcome },
}

/// What tells the messages of the helper apart. The rest of a message can have any form.
#[derive(Deserialize)]
pub(super) struct Head {
    /// The answer to the first message has none.
    pub message: Option<IgnoredAny>,
    pub version: Option<u64>,
}

/// The answer to the first message.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(super) struct Ready {
    #[serde(rename = "version")]
    _version: IgnoredAny,
    /// The commit that the helper was built from, when it knows that.
    #[serde(deserialize_with = "nullable")]
    pub commit: Option<Bytes>,
    /// Why the helper is not ready.
    #[serde(deserialize_with = "nullable")]
    pub refusal: Option<Bytes>,
}

/// What the helper says after its answer.
#[derive(Deserialize)]
#[serde(tag = "message", rename_all = "kebab-case", deny_unknown_fields)]
pub(super) enum FromHelper {
    Serves {
        tent: Bytes,
        /// Why the helper does not serve the tent.
        #[serde(deserialize_with = "nullable")]
        refusal: Option<Bytes>,
    },
    /// Asks to be told when a login is renewed.
    Wait {
        number: u64,
        tent: Bytes,
        /// The place of the login's entry among those of the tent.
        entry: usize,
    },
    /// Words for the file of faults.
    Report { text: Bytes },
}
