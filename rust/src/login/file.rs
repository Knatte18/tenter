//! Reads the file that a program keeps its real login in, and tells when the key in it ends.
//! No error here holds any part of such a file.

use std::ffi::OsString;
use std::fmt;
use std::fs::File;
use std::io::{self, Read};
use std::os::unix::ffi::OsStrExt;
use std::path::Path;
use std::thread;
use std::time::{Duration, Instant};

use base64::Engine;
use base64::alphabet;
use base64::engine::general_purpose::{GeneralPurpose, NO_PAD};
use jiff::SignedDuration;
use jiff::civil::DateTime;
use rustix::fs::{CWD, OFlags};
use rustix::io::Errno;
use serde_json::{Map, Value};

use crate::tent::open;

/// The most bytes that a login file can hold.
const MAX_SIZE: u64 = 1 << 20;

/// How long a file that is being written has to become whole.
const PATIENCE: Duration = Duration::from_secs(1);

/// The time between two looks at such a file.
const PAUSE: Duration = Duration::from_millis(20);

/// The least number that stands for milliseconds since 1970 and not for seconds.
/// It is the year 5138 as seconds, and 1973 as milliseconds.
const LEAST_MILLISECONDS: f64 = 1e11;

/// The least number that stands for neither.
const TOO_LARGE: f64 = 1e15;

/// What a login file held when it was read.
pub struct LoginFile {
    fields: Map<String, Value>,
}

/// Why a login file cannot be used.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Unusable {
    Missing,
    NotOrdinary,
    /// It holds more than 1 MiB.
    TooLarge,
    /// It does not hold a whole JSON object.
    NotWhole,
    /// The kernel refused to open or read it. The error is `LOOP` for a path with a link in it.
    Refused(Errno),
}

impl fmt::Display for Unusable {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Missing => formatter.write_str("the login file is missing"),
            Self::NotOrdinary => formatter.write_str("the login file is not an ordinary file"),
            Self::TooLarge => formatter.write_str("the login file holds more than 1 MiB"),
            Self::NotWhole => {
                formatter.write_str("the login file does not hold a whole JSON object")
            }
            Self::Refused(error) => write!(formatter, "the login file cannot be read: {error}"),
        }
    }
}

impl From<io::Error> for Unusable {
    fn from(error: io::Error) -> Self {
        Self::Refused(Errno::from_io_error(&error).unwrap_or(Errno::IO))
    }
}

impl LoginFile {
    /// Returns what the login file at the path holds now. The path must be looked up, and no link in it is followed.
    /// It waits up to a second for a file that is being written.
    pub fn read(path: &Path) -> Result<Self, Unusable> {
        let begun = Instant::now();
        loop {
            if let Some(fields) = object_in(&read_ordinary_file(path)?) {
                return Ok(Self { fields });
            }
            if begun.elapsed() >= PATIENCE {
                return Err(Unusable::NotWhole);
            }
            thread::sleep(PAUSE);
        }
    }

    /// Returns when the key ends, in nanoseconds since the start of 1970.
    /// `field` leads to the end in the file, with one name for each level.
    /// The end is given as seconds or milliseconds since 1970, as a date with a time zone,
    /// or as a JWT that holds its own end. There is none for anything else.
    pub fn end(&self, field: &[OsString]) -> Option<i128> {
        let (first, others) = field.split_first()?;
        let mut found = self.fields.get(first.to_str()?)?;
        for name in others {
            found = found.get(name.to_str()?)?;
        }
        match found {
            Value::Number(count) => end_from_number(count.as_f64()?),
            Value::String(text) => end_of_date(text).or_else(|| end_of_jwt(text)),
            _ => None,
        }
    }
}

/// Returns the content of the ordinary file at the path.
fn read_ordinary_file(path: &Path) -> Result<Vec<u8>, Unusable> {
    // A pipe in the place of the file would otherwise make this process wait.
    let to_read = OFlags::RDONLY | OFlags::NONBLOCK | OFlags::NOCTTY | OFlags::CLOEXEC;
    let opened = match open::without_links_as(CWD, path.as_os_str().as_bytes(), to_read) {
        Err(Errno::NOENT) => return Err(Unusable::Missing),
        opened => File::from(opened.map_err(Unusable::Refused)?),
    };
    if !opened.metadata()?.is_file() {
        return Err(Unusable::NotOrdinary);
    }
    let mut content = Vec::new();
    opened.take(MAX_SIZE + 1).read_to_end(&mut content)?;
    if content.len() as u64 > MAX_SIZE {
        return Err(Unusable::TooLarge);
    }
    Ok(content)
}

/// Returns the one JSON object that the content holds, and nothing when it holds anything else.
/// Bytes that are no UTF-8, and escapes of a surrogate that is not half of a pair, stand for the sign U+FFFD.
fn object_in(content: &[u8]) -> Option<Map<String, Value>> {
    let mut text = String::from_utf8_lossy(content).into_owned().into_bytes();
    replace_lone_surrogates(&mut text);
    serde_json::from_slice(&text).ok()
}

/// Puts the escape of the sign U+FFFD in the place of each escape of a surrogate that is not half of a pair.
fn replace_lone_surrogates(text: &mut [u8]) {
    let mut at = 0;
    while let Some(found) = text
        .get(at..)
        .and_then(|rest| rest.iter().position(|&byte| byte == b'\\'))
    {
        at += found;
        let escape = &text[at..];
        at += match surrogate_in(escape) {
            // The sign after the backslash begins no escape, also when it is a backslash.
            None => 2,
            Some(..0xDC00)
                if escape
                    .get(6..)
                    .and_then(surrogate_in)
                    .is_some_and(|next| next >= 0xDC00) =>
            {
                12
            }
            Some(_) => {
                text[at..at + 6].copy_from_slice(br"\ufffd");
                6
            }
        };
    }
}

/// Returns the surrogate that the text begins with the escape of, and nothing when it begins with no such escape.
fn surrogate_in(text: &[u8]) -> Option<u16> {
    let digits = text.strip_prefix(br"\u")?.get(..4)?;
    if !digits.iter().all(u8::is_ascii_hexdigit) {
        return None;
    }
    let code = u16::from_str_radix(std::str::from_utf8(digits).ok()?, 16).ok()?;
    (0xD800..=0xDFFF).contains(&code).then_some(code)
}

/// Returns the time that lies `count` seconds or milliseconds after the start of 1970, in nanoseconds.
/// There is none for a number that is neither.
fn end_from_number(count: f64) -> Option<i128> {
    if !(count > 0.0 && count < TOO_LARGE) {
        return None;
    }
    let unit = if count >= LEAST_MILLISECONDS {
        Duration::from_millis(1)
    } else {
        Duration::from_secs(1)
    };
    Some(count as i128 * unit.as_nanos() as i128)
}

/// Returns the time of a date as RFC 3339 has it, in nanoseconds since the start of 1970, and nothing for another text.
fn end_of_date(text: &str) -> Option<i128> {
    const DATE: &str = "0000-00-00T00:00:00";
    // A point and as many digits as the library takes.
    const LONGEST_FRACTION: usize = 10;
    const START: DateTime = DateTime::constant(1970, 1, 1, 0, 0, 0, 0);
    let (date, rest) = text.split_at_checked(DATE.len())?;
    let digits = |text: &str| text.bytes().take_while(u8::is_ascii_digit).count();
    let (fraction, zone) = match rest.strip_prefix('.').map(digits) {
        None => ("", rest),
        Some(0) => return None,
        Some(count) => rest.split_at(count + 1),
    };
    // The library also takes other forms, such as a space for the T, and the second 60.
    if !has_form(date, DATE) || date.ends_with("60") {
        return None;
    }
    let fraction = fraction.get(..LONGEST_FRACTION).unwrap_or(fraction);
    // Its times with a zone end a day before the year 9999 does, and some programs write the last second of that year.
    let there: DateTime = format!("{date}{fraction}").parse().ok()?;
    let ahead = ahead_of_utc(zone)?;
    Some(there.duration_since(START).as_nanos() - ahead.as_nanos())
}

/// Returns how far the clocks of a zone as RFC 3339 has it are ahead of UTC, and nothing for another text.
fn ahead_of_utc(zone: &str) -> Option<SignedDuration> {
    if zone == "Z" {
        return Some(SignedDuration::ZERO);
    }
    let is_ahead = has_form(zone, "+00:00");
    if !is_ahead && !has_form(zone, "-00:00") {
        return None;
    }
    let hours: i64 = zone[1..3].parse().ok()?;
    let minutes: i64 = zone[4..].parse().ok()?;
    let distance = SignedDuration::from_mins(hours * 60 + minutes);
    let is_known = hours < 24 && minutes < 60;
    is_known.then_some(if is_ahead { distance } else { -distance })
}

/// Reports whether the text is `form` with any digit in the place of each 0.
fn has_form(text: &str, form: &str) -> bool {
    let fits = |(sign, wanted): (u8, u8)| match wanted {
        b'0' => sign.is_ascii_digit(),
        _ => sign == wanted,
    };
    text.len() == form.len() && text.bytes().zip(form.bytes()).all(fits)
}

/// Returns the end that a JWT names in its own `exp`, and nothing for a text that is no JWT or names none.
fn end_of_jwt(text: &str) -> Option<i128> {
    let parts: Vec<&str> = text.split('.').collect();
    let [_, claims, _] = parts[..] else {
        return None;
    };
    // Go takes line breaks and unused bits that are set in base64, so they are taken here too.
    let lenient = NO_PAD.with_decode_allow_trailing_bits(true);
    let claims = claims.trim_end_matches('=').replace(['\r', '\n'], "");
    let content = GeneralPurpose::new(&alphabet::URL_SAFE, lenient)
        .decode(claims)
        .ok()?;
    end_from_number(object_in(&content)?.get("exp")?.as_f64()?)
}
