//! The form of what a tent asks the camp for and of the answer, and the sending of the one and waiting for the other.

use std::io::{ErrorKind, Read, Write};
use std::net::Shutdown;
use std::os::unix::net::UnixStream;
use std::time::Duration;

use serde::{Deserialize, Serialize};

use crate::escape::readable;
use crate::list::Object;
use crate::listening::LONGEST_SENDING;
use crate::refusal::Refusal;

/// The name of the socket in the socket folder of each tent.
pub const SOCKET_NAME: &str = "ask";

/// Where the socket lies in a tent.
const SOCKET: &str = "/run/tenter/sockets/ask";

/// The version of the form that requests and answers have.
const FORM_VERSION: u64 = 1;

/// The most bytes of a request, which is more than any that can be granted takes.
const LONGEST_REQUEST: u64 = 16 << 10;

/// The most bytes of an answer that are read.
const LONGEST_ANSWER: u64 = 1 << 20;

/// How long the camp may take to answer. Others of the same tent can be answered first.
const LONGEST_WAIT: Duration = Duration::from_mins(2);

/// Asks for one line more in the policy.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Request {
    version: u64,
    pub key: String,
    pub value: String,
    pub reason: String,
}

/// The version of a request or an answer, whose rest can have any form when it is another one than this program's.
#[derive(Deserialize)]
struct Version {
    version: u64,
}

/// What came of a request.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Answer {
    version: u64,
    /// The number of the proposal. There is none when it was refused.
    number: Option<u64>,
    /// Why it was refused, which is not safe to print. It is empty when it was not.
    refusal: String,
}

impl Request {
    /// Reads the request, or returns why it cannot be read.
    pub fn read(from: impl Read) -> Result<Self, String> {
        let mut content = Vec::new();
        let read = from.take(LONGEST_REQUEST + 1).read_to_end(&mut content);
        read.map_err(|error| match error.kind() {
            ErrorKind::TimedOut => format!(
                "the request had not come after {}s",
                LONGEST_SENDING.as_secs()
            ),
            _ => "the request was cut off".to_owned(),
        })?;
        if content.len() as u64 > LONGEST_REQUEST {
            return Err(format!(
                "the request holds more than {LONGEST_REQUEST} bytes"
            ));
        }
        read_form(&content)
    }
}

impl From<Result<u64, String>> for Answer {
    fn from(outcome: Result<u64, String>) -> Self {
        let (number, refusal) = match outcome {
            Ok(number) => (Some(number), String::new()),
            Err(refusal) => (None, refusal),
        };
        Self {
            version: FORM_VERSION,
            number,
            refusal,
        }
    }
}

/// Reads the one object in the content, or returns why it cannot be read.
fn read_form<T: for<'de> Deserialize<'de>>(content: &[u8]) -> Result<T, String> {
    match serde_json::from_slice(content) {
        Ok(Object(Version { version })) if version != FORM_VERSION => {
            return Err("the camp is of another version of tenter than this tent: \
                 someone outside must run tenter up and start a new tent"
                .to_owned());
        }
        _ => {}
    }
    let read: Result<Object<T>, _> = serde_json::from_slice(content);
    read.map(|Object(read)| read)
        .map_err(|_| "it has no known form: the camp takes only what tenter ask sends".to_owned())
}

/// Asks the camp from inside a tent for the value in the list under the key, and returns the number of the proposal.
pub fn send(key: &str, value: &str, reason: &str) -> Result<u64, Refusal> {
    let request = Request {
        version: FORM_VERSION,
        key: key.to_owned(),
        value: value.to_owned(),
        reason: reason.to_owned(),
    };
    let content = serde_json::to_vec(&request)
        .map_err(|error| Refusal::because("the request cannot be written", error))?;
    let mut connection = UnixStream::connect(SOCKET).map_err(|error| match error.kind() {
        ErrorKind::NotFound | ErrorKind::ConnectionRefused => Refusal::new(
            "the camp does not answer: try again in a few seconds, \
             and when that does not help, someone outside the tent must run tenter up",
        ),
        _ => Refusal::because("the camp cannot be reached", error),
    })?;
    let failed = |error| Refusal::because("the camp gave no answer", error);
    connection
        .set_read_timeout(Some(LONGEST_WAIT))
        .map_err(failed)?;
    // The camp can refuse before it has read all, and what it says then tells more than these errors.
    let _ = connection.write_all(&content);
    let _ = connection.shutdown(Shutdown::Write);
    let mut content = Vec::new();
    // A camp that closes with a part of the request unread resets the connection after its answer.
    let read = connection.take(LONGEST_ANSWER).read_to_end(&mut content);
    if content.is_empty() {
        read.map_err(failed)?;
        return Err(Refusal::new("the camp gave no answer: try again"));
    }
    let answer: Answer = read_form(&content).map_err(Refusal::new)?;
    answer
        .number
        .ok_or_else(|| Refusal::new(readable(answer.refusal.as_bytes())))
}
