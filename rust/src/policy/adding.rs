//! Adds one value to one list of a policy, and leaves every other byte of the file as it is.

use super::yaml::{Content, Node, Pair};
use super::{Reader, has_only, read_policy};

/// The signs beside ASCII letters and digits that mean nothing special anywhere in a text without quotes.
pub(super) const PLAIN_SIGNS: &str = "._-/+";

/// The word that stands for nothing in YAML when it has no quotes, in small letters.
const EMPTY_WORD: &str = "null";

/// Returns the line that lists the value alone under the key, as in `network: [nrk.no]`.
/// The value must hold no control character.
pub fn line_with(key: &str, value: &str) -> String {
    line_of(key, &[value])
}

/// Returns the line that lists the values under the key, as in `packs: [git, go]`.
/// No value may hold a control character.
pub(super) fn line_of(key: &str, values: &[&str]) -> String {
    let values: Vec<String> = values.iter().map(|value| written(value)).collect();
    format!("{key}: [{}]", values.join(", "))
}

/// Reports whether the list under the key of a policy holds the value as a text.
/// Content that cannot be read as a policy holds none.
pub fn lists_value(content: &[u8], key: &str, value: &str) -> bool {
    let Ok(pairs) = Reader::new(b"", false).pairs(content) else {
        return false;
    };
    let list = pairs.iter().find(|(word, _)| word.text() == key);
    let Some(Content::List(entries)) = list.map(|(_, list)| &list.content) else {
        return false;
    };
    entries
        .iter()
        .any(|entry| matches!(&entry.content, Content::Text { text, .. } if text == value))
}

/// Returns the content of a policy with the value last in the list under the key,
/// or with a new line at the end when the policy lacks the key.
/// It returns nothing unless the new content is known to say what the old one does, with that one value more.
/// The value must hold no control character.
pub fn add_value(content: &[u8], key: &str, value: &str) -> Option<Vec<u8>> {
    let reader = Reader::new(b"", false);
    let (source, old) = reader.source_and_pairs(content).ok()?;
    // The places of the nodes are those of the file only when no space was added to read it.
    let start = content.len().checked_sub(source.len())?;
    if &content[start..] != source.as_bytes() {
        return None;
    }
    let list = old.iter().find(|(word, _)| word.text() == key);
    let (at, added) = match list {
        Some((_, list)) => place_in_list(&source, list, &written(value))?,
        None => place_at_end(&source, &line_with(key, value)),
    };
    let at = start + at;
    let new = [&content[..at], added.as_bytes(), &content[at..]].concat();
    read_policy(b"", &new).ok()?;
    let mut read = reader.pairs(&new).ok()?;
    let rest = take_last(&mut read, key, value)?;
    if list.is_none() && (rest > 0 || read.pop()?.0.text() != key) {
        return None;
    }
    are_same(&old, &read).then_some(new)
}

/// Returns the value as it is written in a list, in quotes when a sign in it could mean something there.
/// The value must hold no control character.
pub(crate) fn written(value: &str) -> String {
    let starts_plain = value.starts_with(|first: char| first.is_ascii_alphanumeric())
        || ["/", "~/", "."]
            .iter()
            .any(|start| value.starts_with(start));
    let rest = value.strip_prefix('~').unwrap_or(value);
    if starts_plain && has_only(rest, PLAIN_SIGNS) && !value.eq_ignore_ascii_case(EMPTY_WORD) {
        return value.to_owned();
    }
    format!("'{}'", value.replace('\'', "''"))
}

/// Returns the byte of the source where a further entry of the list goes, and what is to stand there.
/// `entry` is written as in a list. There is nothing when the node is no list, or has a form that is not known.
fn place_in_list(source: &str, list: &Node, entry: &str) -> Option<(usize, String)> {
    let Content::List(entries) = &list.content else {
        return None;
    };
    let opening = byte_at(source, list.start);
    if source[opening..].starts_with('[') {
        return Some(match entries.last() {
            Some(last) => (byte_at(source, last.end), format!(", {entry}")),
            None => (opening + 1, entry.to_owned()),
        });
    }
    let last = entries.last()?;
    let first_byte = byte_at(source, last.start);
    let line_start = source[..first_byte].rfind('\n').map_or(0, |end| end + 1);
    let before = &source[line_start..first_byte];
    let indentation = &before[..before.len() - before.trim_start_matches(' ').len()];
    if !before[indentation.len()..].starts_with('-') {
        return None;
    }
    let line = format!("{indentation}- {entry}");
    let end = byte_at(source, last.end);
    Some(match source[end..].find('\n') {
        Some(length) => (end + length + 1, line + line_end(source)),
        None => (source.len(), format!("{}{line}", line_end(source))),
    })
}

/// Returns the end of the source, and what is to stand there to give it one line more.
fn place_at_end(source: &str, line: &str) -> (usize, String) {
    let end = line_end(source);
    let before = if source.is_empty() || source.ends_with('\n') {
        ""
    } else {
        end
    };
    (source.len(), format!("{before}{line}{end}"))
}

/// Returns what ends a line in the source.
fn line_end(source: &str) -> &'static str {
    if source.contains("\r\n") {
        "\r\n"
    } else {
        "\n"
    }
}

/// Returns the byte where the character with the index begins, or the end of the source.
fn byte_at(source: &str, index: usize) -> usize {
    let found = source.char_indices().nth(index);
    found.map_or(source.len(), |(at, _)| at)
}

/// Takes the last entry out of the list under the key when it is the value, and returns how many are left.
fn take_last(pairs: &mut [Pair], key: &str, value: &str) -> Option<usize> {
    let (_, list) = pairs.iter_mut().find(|(word, _)| word.text() == key)?;
    let Content::List(entries) = &mut list.content else {
        return None;
    };
    let last = entries.pop()?;
    let is_value = matches!(&last.content, Content::Text { text, .. } if text == value);
    is_value.then_some(entries.len())
}

/// Reports whether the pairs say the same in the same order, wherever they stand.
fn are_same(some: &[Pair], others: &[Pair]) -> bool {
    some.len() == others.len()
        && some
            .iter()
            .zip(others)
            .all(|(one, other)| is_same(&one.0, &other.0) && is_same(&one.1, &other.1))
}

/// Reports whether the nodes say the same, wherever they stand.
fn is_same(one: &Node, other: &Node) -> bool {
    match (&one.content, &other.content) {
        (
            Content::Text { text, is_plain },
            Content::Text {
                text: other,
                is_plain: is_other_plain,
            },
        ) => text == other && is_plain == is_other_plain,
        (Content::List(some), Content::List(others)) => {
            some.len() == others.len()
                && some
                    .iter()
                    .zip(others)
                    .all(|(one, other)| is_same(one, other))
        }
        (Content::Map(some), Content::Map(others)) => are_same(some, others),
        _ => false,
    }
}
