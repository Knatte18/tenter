//! The form of a request to the git guard and of its answer, and the sending of the one and waiting for the other.

use std::io::{BufReader, ErrorKind, Write};
use std::net::Shutdown;
use std::os::unix::net::UnixStream;

use serde::{Deserialize, Serialize};

use crate::list::Bytes;
use crate::refusal::Refusal;

/// Where the guard's socket lies in a tent.
const SOCKET: &str = "/run/tenter/sockets/door";

/// The version of the form that requests and answers have.
const FORM_VERSION: u64 = 1;

/// The most bytes of a request.
const LONGEST_REQUEST: usize = 4 << 20;

/// Asks the guard for one command of git.
#[derive(Serialize)]
pub struct Request {
    /// The full path of the working folder.
    pub folder: Bytes,
    pub command: &'static str,
    /// The options without a text of their own, each in its long form.
    pub options: Vec<String>,
    /// The message of a commit, when one is given.
    pub message: Option<Bytes>,
    /// What the command is about, as git takes it on its command line, seen from the folder.
    pub paths: Vec<Bytes>,
}

/// A request as it is sent.
#[derive(Serialize)]
struct Versioned<'a> {
    version: u64,
    #[serde(flatten)]
    request: &'a Request,
}

/// What came of a request.
#[derive(Default, Deserialize)]
#[serde(default)]
pub struct Answer {
    version: u64,
    /// What the command wrote.
    pub output: Option<Bytes>,
    /// What the command wrote as errors.
    pub errors: Option<Bytes>,
    /// The exit code of the command.
    pub code: i32,
}

/// Sends the request from inside a tent to the guard of its camp, and returns the answer.
/// A refusal says what the one in the tent can do about it.
pub fn ask(request: &Request) -> Result<Answer, Refusal> {
    let version = FORM_VERSION;
    let content = serde_json::to_vec(&Versioned { version, request })
        .map_err(|error| Refusal::because("the request cannot be written", error))?;
    if content.len() > LONGEST_REQUEST {
        return Err(Refusal::new(format!(
            "the command holds more than the {LONGEST_REQUEST} bytes that the git guard takes: \
             name fewer paths, or write a shorter message"
        )));
    }
    let mut connection = UnixStream::connect(SOCKET).map_err(|error| match error.kind() {
        ErrorKind::NotFound | ErrorKind::ConnectionRefused => Refusal::new(
            "the git guard does not answer: someone outside the tent must run tenter up",
        ),
        _ => Refusal::because("the git guard cannot be reached", error),
    })?;
    // The guard can refuse before it has read all, and what it says then tells more than these errors.
    let _ = connection.write_all(&content);
    let _ = connection.shutdown(Shutdown::Write);
    let answers = serde_json::Deserializer::from_reader(BufReader::new(connection));
    let Some(Ok(answer)) = answers.into_iter::<Answer>().next() else {
        return Err(Refusal::new(
            "the git guard gave no answer: look with git status and git log at whether the command was done, \
             and when it was not, try again",
        ));
    };
    if answer.version != FORM_VERSION {
        return Err(Refusal::new(
            "the git guard is of another version of tenter than this tent: \
             someone outside must run tenter up and start a new tent",
        ));
    }
    Ok(answer)
}
