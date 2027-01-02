//! Reads YAML into nodes that keep their line numbers, and refuses the parts of YAML that a policy does not use.

use std::collections::HashMap;
use std::str;

use saphyr_parser::{Event, Parser, ScalarStyle, ScanError, Span, StrInput, Tag};

use super::misspaced::mistake_behind;
use super::spacing::read_with_spaces;
use super::{LineError, Reader};

/// The words that are filled in only in the content of ready-made files.
/// The first stands for the false key of the tent.
/// The second is followed by the name of a variable and a `}`, and stands for the address that the variable gets.
const WORDS_OF_FILES: [&str; 2] = ["${false-key}", "${via:"];

/// A key and its value.
pub type Pair = (Node, Node);

/// A text, a list or a map in the file.
pub struct Node {
    /// Counts from 1.
    pub line: usize,
    pub content: Content,
    /// Where the node begins in the text that was read, counted in characters.
    pub start: usize,
    /// Where the node ends in that text, or the last text in it when the node has no sign of its own at its end.
    pub end: usize,
    /// Whether the node is an alias, or has an anchor or a tag, which then stands where the node begins.
    is_marked: bool,
}

/// What a node holds.
pub enum Content {
    Text {
        text: String,
        /// Whether the text stands without quotes, on its own line.
        is_plain: bool,
    },
    List(Vec<Node>),
    Map(Vec<Pair>),
}

impl Node {
    /// Returns the text of the node, which is empty for a list and a map.
    pub fn text(&self) -> &str {
        match &self.content {
            Content::Text { text, .. } => text,
            Content::List(_) | Content::Map(_) => "",
        }
    }

    /// Reports whether nothing stands where the node is.
    pub(super) fn is_missing(&self) -> bool {
        matches!(&self.content, Content::Text { text, is_plain: true } if text.is_empty())
    }
}

impl Reader {
    /// Returns the keys and values of the only document in `content`, and none when that is empty.
    pub(super) fn pairs(&self, content: &[u8]) -> Result<Vec<Pair>, LineError> {
        self.source_and_pairs(content).map(|(_, pairs)| pairs)
    }

    /// Returns the keys and values of the only document in `content`, and none when that is empty.
    /// Before them comes the text that their places are counted in,
    /// which is that of `content` without a byte order mark, and may have spaces added.
    pub(super) fn source_and_pairs(
        &self,
        content: &[u8],
    ) -> Result<(String, Vec<Pair>), LineError> {
        let source = self.checked_text(content)?;
        let (spaced, documents) =
            read_with_spaces(source, |text| Documents(Parser::new_from_str(text)).read());
        let mut documents = documents
            .map_err(|error| self.parser_error(&spaced, &error))?
            .into_iter();
        let Some((_, root)) = documents.next() else {
            return Ok((spaced, Vec::new()));
        };
        if let Some((line, _)) = documents.next() {
            let second = self.position(line);
            return Err(
                second.refuse("a second document starts here, and the file can hold only one")
            );
        }
        self.check_form(&spaced, &root)?;
        match root.content {
            Content::Map(pairs) => Ok((spaced, pairs)),
            _ => {
                self.check_space_after_colon(&root)?;
                let reason = "the file must hold lines such as read: [/usr/share/dict]";
                Err(self.refuse(&root, reason))
            }
        }
    }

    /// Returns the text of a file without the byte order mark at its start.
    /// It refuses a text that is not UTF-8, or that holds a sign which readers of YAML take in different ways.
    fn checked_text<'a>(&self, content: &'a [u8]) -> Result<&'a str, LineError> {
        let text = str::from_utf8(content).map_err(|error| {
            let before = &content[..error.valid_up_to()];
            let line = line_after(&String::from_utf8_lossy(before));
            let reason = "this line is not UTF-8: save the file as UTF-8";
            self.position(line).refuse(reason)
        })?;
        let text = text.strip_prefix('\u{feff}').unwrap_or(text);
        let Some((at, sign)) = text.char_indices().find(|&(_, sign)| is_refused(sign)) else {
            return Ok(text);
        };
        let line = line_after(&text[..at]);
        let number = u32::from(sign);
        Err(self.position(line).refuse(format!(
            "the sign U+{number:04X} is not allowed, and an editor may not show it: remove it"
        )))
    }

    /// Returns the error that the parser found in `source`, with the file and the line.
    fn parser_error(&self, source: &str, error: &ScanError) -> LineError {
        let marker = error.marker();
        // The end of the file counts as a line of its own in the parser.
        let last_line = line_after(source.trim_end_matches(['\n', '\r']));
        let position = self.position(marker.line().min(last_line));
        let word = word_at(source, marker.index());
        if word.starts_with('*') {
            return position.refuse(mark_refusal(&word));
        }
        let is_open = |start: &str| Documents(Parser::new_from_str(start)).read().is_err();
        if let Some((line, reason)) = mistake_behind(source, error, is_open) {
            return self.position(line).refuse(reason);
        }
        position.refuse(format!("not valid YAML: {}", error.info()))
    }

    /// Refuses what no line can hold, in the node and everything below it.
    fn check_form(&self, source: &str, node: &Node) -> Result<(), LineError> {
        if node.is_marked {
            return Err(self.refuse(node, mark_refusal(&mark_at(source, node.start))));
        }
        match &node.content {
            Content::Text { text, .. } => self.check_words(node, text),
            Content::List(entries) => entries
                .iter()
                .try_for_each(|entry| self.check_form(source, entry)),
            Content::Map(pairs) => {
                self.check_keys(pairs)?;
                let mut end_before = node.start;
                pairs.iter().try_for_each(|(key, value)| {
                    self.check_form(source, key)?;
                    self.check_key(source, end_before, key)?;
                    self.check_form(source, value)?;
                    end_before = value.end;
                    self.check_value_of(key, value)
                })
            }
        }
    }

    /// Refuses a key that is empty, a list or a map.
    /// `end_before` is where in `source` ends what stands before the key, counted in characters.
    fn check_key(&self, source: &str, end_before: usize, key: &Node) -> Result<(), LineError> {
        const FORM: &str = "write a text before the :, as in read: [/usr/share/dict]";
        let kind = match &key.content {
            Content::Text { text, .. } if text.is_empty() => {
                let line = question_mark_line(source, end_before, key.start).unwrap_or(key.line);
                let reason = format!("the key is empty: {FORM}");
                return Err(self.position(line).refuse(reason));
            }
            Content::Text { .. } => return Ok(()),
            Content::List(_) => "list",
            Content::Map(_) => "map",
        };
        let written: String = source
            .chars()
            .skip(key.start)
            .take(key.end - key.start)
            .collect();
        let first_line = written.split(['\n', '\r']).next().unwrap_or_default();
        let reason = format!("{first_line} is a {kind}, which cannot be a key: {FORM}");
        Err(self.refuse(key, reason))
    }

    /// Refuses a key after a `?` that no value follows.
    fn check_value_of(&self, key: &Node, value: &Node) -> Result<(), LineError> {
        // The parser gives such a value the line of what comes next, which can lie past the end of the file.
        if value.is_missing() && value.line > key.line {
            return Err(self.refuse(key, format!("{} has an empty value", key.text())));
        }
        Ok(())
    }

    /// Refuses a text that holds a zero byte, or a word that works only in ready-made files.
    fn check_words(&self, node: &Node, text: &str) -> Result<(), LineError> {
        if text.contains('\0') {
            return Err(self.refuse(node, "a zero byte is not allowed"));
        }
        match WORDS_OF_FILES.iter().find(|&&word| text.contains(word)) {
            Some(word) => Err(self.refuse(
                node,
                format!("{word} works only inside a file that a line under files puts in the tent"),
            )),
            None => Ok(()),
        }
    }

    /// Refuses a key that is given twice in one map.
    fn check_keys(&self, pairs: &[Pair]) -> Result<(), LineError> {
        let mut first_lines = HashMap::new();
        for (key, _) in pairs {
            let text = key.text();
            if text.is_empty() {
                continue;
            }
            if let Some(first) = first_lines.insert(text, key.line) {
                let reason = format!("{text} is given twice, first on line {first}");
                return Err(self.refuse(key, reason));
            }
        }
        Ok(())
    }

    /// Returns what is listed under `key`, of any kind.
    pub(super) fn list<'a>(&self, key: &str, value: &'a Node) -> Result<&'a [Node], LineError> {
        let Content::List(entries) = &value.content else {
            self.check_not_empty(key, value)?;
            let reason = format!("{key} takes a list, such as {key}: [a, b]");
            return Err(self.refuse(value, reason));
        };
        Ok(entries)
    }

    /// Returns the texts listed under `key`.
    pub(super) fn entries<'a>(&self, key: &str, value: &'a Node) -> Result<&'a [Node], LineError> {
        let entries = self.list(key, value)?;
        for entry in entries {
            self.checked(key, entry)?;
        }
        Ok(entries)
    }

    /// Refuses a text under `key` that is empty. A list and a map pass.
    pub(super) fn check_not_empty(&self, key: &str, node: &Node) -> Result<(), LineError> {
        if matches!(node.content, Content::Text { .. }) {
            self.checked(key, node)?;
        }
        Ok(())
    }

    /// Returns the text of a node under `key`, and refuses a node that is not a text or that is empty.
    pub(super) fn checked<'a>(&self, key: &str, node: &'a Node) -> Result<&'a str, LineError> {
        let Content::Text { text, is_plain } = &node.content else {
            let reason = format!("{key} takes a text here, not a list or a map");
            return Err(self.refuse(node, reason));
        };
        if *is_plain && text == "~" {
            let reason = format!("{key} has an empty value, since a ~ alone means nothing in YAML");
            return Err(self.refuse(node, reason));
        }
        if text.is_empty() || *is_plain && matches!(text.as_str(), "null" | "Null" | "NULL") {
            return Err(self.refuse(node, format!("{key} has an empty value")));
        }
        Ok(text)
    }
}

/// The documents of a file that are not read yet.
struct Documents<'a>(Parser<'a, StrInput<'a>>);

impl<'a> Documents<'a> {
    /// Returns the first two documents, or those that there are, each with the line that it starts on.
    /// What follows the second is not read.
    fn read(mut self) -> Result<Vec<(usize, Node)>, ScanError> {
        let mut documents = Vec::new();
        loop {
            match self.next()? {
                (Event::StreamEnd, _) => return Ok(documents),
                (Event::DocumentStart(_), span) => {
                    let (event, first) = self.next()?;
                    documents.push((span.start.line(), self.node(event, first)?));
                    if documents.len() == 2 {
                        return Ok(documents);
                    }
                }
                _ => {}
            }
        }
    }

    /// Returns the next event and where it stands.
    fn next(&mut self) -> Result<(Event<'a>, Span), ScanError> {
        self.0
            .next_event()
            .expect("the end of the file is an event, and nothing is read after it")
    }

    /// Returns the node that begins with the event.
    fn node(&mut self, event: Event<'a>, span: Span) -> Result<Node, ScanError> {
        let mut end = span.end.index();
        let (is_marked, content) = match event {
            Event::Scalar(text, style, anchor, tag) => {
                let is_plain = style == ScalarStyle::Plain;
                let text = text.into_owned();
                let content = Content::Text { text, is_plain };
                (anchor != 0 || is_mark(tag.as_deref()), content)
            }
            Event::SequenceStart(anchor, tag) => {
                let mut entries: Vec<Node> = Vec::new();
                loop {
                    match self.next()? {
                        (Event::SequenceEnd, closing) => {
                            end = end_of(&closing, entries.last(), end);
                            break;
                        }
                        (event, span) => entries.push(self.node(event, span)?),
                    }
                }
                (
                    anchor != 0 || is_mark(tag.as_deref()),
                    Content::List(entries),
                )
            }
            Event::MappingStart(anchor, tag) => {
                let mut pairs: Vec<Pair> = Vec::new();
                loop {
                    let key = match self.next()? {
                        (Event::MappingEnd, closing) => {
                            end = end_of(&closing, pairs.last().map(|(_, value)| value), end);
                            break;
                        }
                        (event, span) => self.node(event, span)?,
                    };
                    let (event, span) = self.next()?;
                    pairs.push((key, self.node(event, span)?));
                }
                (anchor != 0 || is_mark(tag.as_deref()), Content::Map(pairs))
            }
            Event::Alias(_) => (true, Content::List(Vec::new())),
            Event::Nothing
            | Event::StreamStart
            | Event::StreamEnd
            | Event::DocumentStart(_)
            | Event::DocumentEnd
            | Event::SequenceEnd
            | Event::MappingEnd => unreachable!("the parser ends no part before it begins"),
        };
        Ok(Node {
            line: span.start.line(),
            content,
            start: span.start.index(),
            end,
            is_marked,
        })
    }
}

/// Returns where a list or a map ends whose end the parser saw at `closing`, and whose last node is given.
/// `start` counts for one that holds nothing.
fn end_of(closing: &Span, last: Option<&Node>, start: usize) -> usize {
    // Only a bracket takes room. What has none is over at the last text in it, and the parser sees that later.
    if closing.start.index() < closing.end.index() {
        return closing.end.index();
    }
    last.map_or(start, |last| last.end)
}

/// Reports whether the tag of a node is one that the node may not have. A lone `!` says nothing about the node.
fn is_mark(tag: Option<&Tag>) -> bool {
    tag.is_some_and(|tag| !(tag.handle.is_empty() && tag.suffix == "!"))
}

/// Reports whether a file may not hold the sign: a control character, one that ends a line in some readers of YAML
/// and not in others, a byte order mark, or one that is no character.
fn is_refused(sign: char) -> bool {
    match sign {
        '\t' | '\n' | '\r' => false,
        '\u{2028}' | '\u{2029}' | '\u{feff}' | '\u{fffe}' | '\u{ffff}' => true,
        _ => sign.is_control(),
    }
}

/// Returns the line of the `?` that stands between two characters of the source, when one does.
/// Nothing else than blanks, comments and signs of YAML may stand there.
fn question_mark_line(source: &str, from: usize, to: usize) -> Option<usize> {
    let mut is_comment = false;
    let mut between = source
        .char_indices()
        .skip(from)
        .take(to.saturating_sub(from));
    let (at, _) = between.find(|&(_, sign)| {
        match sign {
            '#' => is_comment = true,
            '\n' | '\r' => is_comment = false,
            _ => {}
        }
        sign == '?' && !is_comment
    })?;
    Some(line_after(&source[..at]))
}

/// Returns the line, counted from 1, on which what follows `before` stands.
/// A line ends in a line feed, a carriage return, or the two together.
fn line_after(before: &str) -> usize {
    before.matches(['\n', '\r']).count() - before.matches("\r\n").count() + 1
}

/// Returns the word that begins at a character of the source.
fn word_at(source: &str, index: usize) -> String {
    source
        .chars()
        .skip(index)
        .take_while(|&sign| !sign.is_whitespace() && !",[]{}".contains(sign))
        .collect()
}

/// Returns the first word from a character of the source on that is not a lone `!`.
fn mark_at(source: &str, index: usize) -> String {
    let word = word_at(source, index);
    if word != "!" {
        return word;
    }
    let after = index + 1;
    let blanks = source
        .chars()
        .skip(after)
        .take_while(|sign| sign.is_whitespace())
        .count();
    word_at(source, after + blanks)
}

/// Returns why an alias, an anchor or a tag is refused, which the word begins with.
fn mark_refusal(word: &str) -> String {
    match word.chars().next() {
        Some('*') => {
            format!("an alias, {word}, is not allowed; a name that starts with * needs quotes")
        }
        Some('&') => format!("an anchor, {word}, is not allowed"),
        _ => format!("a tag, {word}, is not allowed"),
    }
}
