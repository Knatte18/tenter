//! Answers what the program outside the tents asks: one JSON object on input, and one on output.

use std::ffi::OsStr;
use std::io::{self, Write};
use std::process::ExitCode;

use serde::Serialize;
use serde::de::DeserializeOwned;

use crate::list::Object;
use crate::refusal::Refusal;
use crate::{escape, kernel};

/// Reads the question on input, and writes what `answer_to` returns for it on output,
/// while it holds the open lock on `.tenter` with the number `lock`.
/// Nothing else in this process may own that lock.
pub fn answer_under_lock<Question: DeserializeOwned, Answer: Serialize>(
    lock: &OsStr,
    answer_to: impl FnOnce(Question) -> Answer,
) -> Result<ExitCode, Refusal> {
    let number = lock.to_str().and_then(|number| number.parse().ok());
    let _lock = number
        .ok_or_else(|| io::ErrorKind::InvalidInput.into())
        .and_then(kernel::take_open_file)
        .map_err(|error| Refusal::because("the lock on .tenter was not handed over", error))?;
    answer(answer_to)
}

/// Reads the question on input, and writes what `answer_to` returns for it on output.
pub fn answer<Question: DeserializeOwned, Answer: Serialize>(
    answer_to: impl FnOnce(Question) -> Answer,
) -> Result<ExitCode, Refusal> {
    let Object(question) = serde_json::from_reader(io::stdin().lock()).map_err(|error| {
        // The message can hold a field as the question has it.
        let reason = escape::text(error.to_string().as_bytes());
        Refusal::because("the question has a wrong form", reason)
    })?;
    let answer = answer_to(question);
    let mut output = io::stdout().lock();
    serde_json::to_writer(&mut output, &answer)
        .map_err(io::Error::from)
        .and_then(|()| output.flush())
        .map_err(|error| Refusal::because("the answer cannot be written", error))?;
    Ok(ExitCode::SUCCESS)
}
