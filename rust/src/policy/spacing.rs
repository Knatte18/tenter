//! Reads a YAML text that the parser refuses for how it is spaced, where other readers of YAML take it:
//! a list or map in brackets or a text in quotes that goes on at a low indentation,
//! and a comment with no space before it.

use saphyr_parser::ScanError;

/// The most bytes that are read again for one file, all times put together, so that no file makes the reading slow.
const MOST_READ_AGAIN: usize = 32 << 20;

/// Reads `source` with `read`, and returns the text that was read last and what `read` returned for it.
/// The text is `source` with spaces added where the parser asks for them,
/// which changes neither what the file means nor on which line anything stands.
pub(super) fn read_with_spaces<T>(
    source: &str,
    read: impl Fn(&str) -> Result<T, ScanError>,
) -> (String, Result<T, ScanError>) {
    let mut text = source.to_owned();
    let mut bytes_left = MOST_READ_AGAIN;
    loop {
        let result = read(&text);
        let Err(error) = &result else {
            return (text, result);
        };
        let places = places_for_spaces(&text, error, |start| read(start).is_err());
        if places.is_empty() || text.len() > bytes_left {
            return (text, result);
        }
        bytes_left -= text.len();
        text = with_spaces(&text, &places);
    }
}

/// Returns the text with a space before each of the bytes, which are in rising order.
fn with_spaces(text: &str, places: &[usize]) -> String {
    let mut spaced = String::with_capacity(text.len() + places.len());
    let mut copied = 0;
    for &at in places {
        spaced.push_str(&text[copied..at]);
        spaced.push(' ');
        copied = at;
    }
    spaced.push_str(&text[copied..]);
    spaced
}

/// Returns the bytes of `text` before which a space may let the parser get past the error, in rising order.
/// `is_open` reports whether a start of the text ends inside brackets or quotes.
fn places_for_spaces(text: &str, error: &ScanError, is_open: impl Fn(&str) -> bool) -> Vec<usize> {
    let at = text
        .char_indices()
        .nth(error.marker().index())
        .map_or(text.len(), |(at, _)| at);
    let line_start = text[..at].rfind(['\n', '\r']).map_or(0, |end| end + 1);
    match error.info() {
        "comments must be separated from other tokens by whitespace" => vec![at],
        // The parser gives these only inside brackets or quotes, where a line may start anywhere.
        "invalid indentation"
        | "invalid indentation in flow construct"
        | "tab cannot be used as indentation" => vec![line_start],
        // This one also comes for a tab outside them, where other readers refuse it too.
        "tabs disallowed within this context (block indentation)"
            if is_open(&text[..line_start]) =>
        {
            vec![line_start]
        }
        // The error stands at the opening quote, and not at the line that breaks the rule.
        "invalid indentation in quoted scalar" => line_starts_in_quotes(text, at),
        _ => Vec::new(),
    }
}

/// Returns where each line begins that continues the quoted text whose opening quote is at the byte `open`.
fn line_starts_in_quotes(text: &str, open: usize) -> Vec<usize> {
    let quoted = &text[open..closing_quote(text, open)];
    quoted
        .match_indices(['\n', '\r'])
        // A space between the two signs that end one line would make two lines of it.
        .filter(|&(at, sign)| !(sign == "\r" && quoted[at + 1..].starts_with('\n')))
        .map(|(at, _)| open + at + 1)
        .collect()
}

/// Returns the byte of the quote that closes the one at the byte `open`, or the length of the text when none does.
fn closing_quote(text: &str, open: usize) -> usize {
    let quote = char::from(text.as_bytes()[open]);
    let mut signs = text[open + 1..].char_indices();
    while let Some((at, sign)) = signs.next() {
        let after = open + 1 + at + 1;
        match sign {
            '\\' if quote == '"' => {
                signs.next();
            }
            // Two single quotes stand for one in the text.
            '\'' if quote == '\'' && text[after..].starts_with('\'') => {
                signs.next();
            }
            _ if sign == quote => return after - 1,
            _ => {}
        }
    }
    text.len()
}
