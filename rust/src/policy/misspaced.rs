//! Finds two mistakes behind an error of the parser, and says what is wrong in plain words:
//! a tab before the first word of a line, and a colon with no space after it.
//! It finds the second also in a text that stands where a map belongs,
//! and in a name that braces leave with no value.

use saphyr_parser::ScanError;

use super::keys::is_key;
use super::yaml::{Content, Node};
use super::{LineError, Reader, has_only};

/// Returns the line of the mistake that led to the error in `source`, counted from 1, and what is wrong there.
/// There is nothing when the error comes from something else.
/// `is_open` reports whether a start of the source ends inside brackets or quotes.
pub(super) fn mistake_behind(
    source: &str,
    error: &ScanError,
    is_open: impl Fn(&str) -> bool,
) -> Option<(usize, String)> {
    // A carriage return ends a line alone too. No place in the text moves, so those of the error still hold.
    let source = source.replace("\r\n", " \n").replace('\r', "\n");
    let lines: Vec<&str> = source.split('\n').collect();
    let text_of = |line: usize| lines.get(line - 1).copied().unwrap_or_default();
    let at = error.marker().line();
    let before = (1..at).rev().find(|&line| has_content(text_of(line)));
    let tab_in = |line: usize| {
        let reason = "a tab stands before the first word, and YAML takes only spaces there";
        begins_with_tab(text_of(line)).then(|| (line, reason.to_owned()))
    };
    // A tab is allowed on a line that begins inside brackets or quotes.
    let tab_outside = |line: usize| {
        let start: usize = source
            .split_inclusive('\n')
            .take(line - 1)
            .map(str::len)
            .sum();
        tab_in(line).filter(|_| !is_open(&source[..start]))
    };
    let colon_in = |line: usize| {
        let key = key_without_space(text_of(line))?;
        Some((line, colon_reason(key)))
    };
    match error.info() {
        "while parsing a block mapping, did not find expected key" => tab_outside(at),
        "tabs disallowed within this context (block indentation)" => tab_in(at),
        // The error stands where the text begins that the line with the tab would go on with.
        "while scanning a plain scalar, found a tab" => (at + 1..=lines.len()).find_map(tab_in),
        "did not find expected <document start>" => before.and_then(tab_outside),
        "simple key expect ':'" | "simple key expected" => {
            before.and_then(colon_in).or_else(|| colon_in(at))
        }
        // This also comes after a line that holds no key, such as an address with a port.
        "mapping values are not allowed in this context" => {
            // The rest of a long command can look like a key that is glued to its value.
            tab_in(at).or_else(|| {
                before
                    .filter(|&line| !goes_on_with_text(&lines, line))
                    .and_then(colon_in)
            })
        }
        "':' may not precede any of `[{` in flow mapping" => {
            let start: String = source.chars().take(error.marker().index()).collect();
            let key = start.rsplit([' ', '\t', '\n', ',', '{', '[']).next()?;
            (!key.is_empty()).then(|| (at, colon_reason(key)))
        }
        _ => None,
    }
}

/// Returns what is wrong with a colon that stands right before the value of the key.
pub(super) fn colon_reason(key: &str) -> String {
    format!("a space must follow the : after {key}")
}

impl Reader {
    /// Refuses a text without quotes that begins with a key and its value with no space between.
    /// Any other node passes.
    pub(super) fn check_space_after_colon(&self, node: &Node) -> Result<(), LineError> {
        if let Content::Text {
            text,
            is_plain: true,
        } = &node.content
            && let Some(key) = key_without_space(text)
        {
            return Err(self.refuse(node, colon_reason(key)));
        }
        Ok(())
    }

    /// Refuses a key with no value that begins with a key and its value with no space between.
    /// It is only for a key that can never hold a colon. Any other passes.
    pub(super) fn check_space_in_name(&self, key: &Node, value: &Node) -> Result<(), LineError> {
        if value.is_missing()
            && let Some(before) = key_without_space(key.text())
        {
            return Err(self.refuse(key, colon_reason(before)));
        }
        Ok(())
    }
}

/// Reports whether the line with this number, counted from 1, goes on with a text that begins above it.
fn goes_on_with_text(lines: &[&str], line: usize) -> bool {
    let (above, from) = lines.split_at(line - 1);
    let column = key_column(from[0]);
    let owner = above
        .iter()
        .rposition(|text| has_content(text) && key_column(text) < column);
    let Some(owner) = owner else {
        return false;
    };
    // The text begins beside the key, or on the first line below it.
    let begins_below = || {
        let first = above[owner + 1..].iter().find(|text| has_content(text));
        first.is_some_and(|first| {
            !first.contains(':') && !first.trim_start().starts_with(['-', '[', '{', '?'])
        })
    };
    holds_text(above[owner]) || begins_below()
}

/// Returns the number of bytes before the first word of the line, or before its key in an entry of a list.
fn key_column(line: &str) -> usize {
    line.len() - line.trim_start().trim_start_matches("- ").len()
}

/// Reports whether a text stands after the key of the line, and not a list or a map in brackets.
fn holds_text(line: &str) -> bool {
    line.split_once(": ").is_some_and(|(_, after)| {
        let value = after.trim_start();
        !value.is_empty() && !value.starts_with(['#', '[', '{'])
    })
}

/// Reports whether the line holds more than blanks and a comment.
fn has_content(line: &str) -> bool {
    let text = line.trim_start();
    !text.is_empty() && !text.starts_with('#')
}

/// Reports whether a tab stands before the first word of the line, which has one.
fn begins_with_tab(line: &str) -> bool {
    let blanks = &line[..line.len() - line.trim_start().len()];
    has_content(line) && blanks.contains('\t')
}

/// Returns the key that the line begins with, when its value follows the colon with no space between.
/// A word that no policy knows as a key counts only when the line is no entry of a list,
/// and cannot be read as an address with a port or as a path with a colon in it.
fn key_without_space(line: &str) -> Option<&str> {
    let trimmed = line.trim_start();
    let text = trimmed.trim_start_matches("- ");
    let (key, value) = text.split_once(':')?;
    let is_glued = !value.is_empty()
        && !value.starts_with(|first: char| first.is_whitespace())
        && !value.starts_with("//");
    let can_be_key = is_key(key) || !trimmed.starts_with("- ") && can_be_value(value);
    (is_glued && can_be_key && !key.is_empty() && has_only(key, "-_./~")).then_some(key)
}

/// Reports whether what follows a colon can be a value that lacks its space,
/// and is neither a port nor the rest of a path.
fn can_be_value(after_colon: &str) -> bool {
    let is_end = |sign: char| sign.is_whitespace() || ",]}".contains(sign);
    let first_word = after_colon.split(is_end).next().unwrap_or_default();
    let written = after_colon
        .split(" #")
        .next()
        .unwrap_or_default()
        .trim_end();
    !first_word.bytes().all(|byte| byte.is_ascii_digit())
        && !written.contains(": ")
        && !written.ends_with([':', ',', ']', '}'])
}
