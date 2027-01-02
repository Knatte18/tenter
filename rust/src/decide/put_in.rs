//! Turns the lines under `files` into places that hold a ready-made file.

use std::fs;
use std::os::unix::ffi::OsStrExt;

use super::levels::{Decisions, Level, strongest};
use super::lines::{Gathered, Rule, Source, UsedLink};
use super::look_up::{Found, as_path, explain, join, look_up, names, parent};
use super::making::{Refused, position_text};
use super::refused::refused_reason;
use super::sources::State;
use crate::finished;
use crate::list::is_covered;
use crate::packs::Collection;
use crate::policy::PutInFile;
use crate::repositories::top_folder;

/// The word in a ready-made file that stands for the top folder of the repository.
const REPOSITORY_WORD: &[u8] = b"${repository}";

/// The word in a ready-made file that stands for the false key of the tent.
const FALSE_KEY_WORD: &str = "${false-key}";

/// What the word begins with that stands for the address a variable under `via` gets.
const VIA_START: &[u8] = b"${via:";

/// Where the ready-made files of the policy or of one pack are read from.
enum ReadyMade {
    /// A folder, as a path in the `_tenter` folder.
    Folder(String),
    /// The program itself, for the shipped pack with this name, which has no copy.
    Shipped(String),
}

impl Gathered<'_> {
    /// Adds the ready-made files that the policy and the packs put in the tent.
    /// All other rules must be known, but for the missing folders under `exclude`.
    pub fn add_files(&mut self) -> Result<(), Refused> {
        let decided = self.decide()?;
        let sources = self.input.sources;
        let own = ReadyMade::Folder("files".to_owned());
        for file in &sources.policy.lines.files {
            self.add_file(file, &own, true, &decided)?;
        }
        for pack in &sources.packs {
            let ready_made = if pack.state == State::NotCopied {
                ReadyMade::Shipped(pack.name.clone())
            } else {
                ReadyMade::Folder(format!("packs/{}", pack.name))
            };
            for file in &pack.lines.files {
                self.add_file(file, &ready_made, false, &decided)?;
            }
        }
        Ok(())
    }

    /// Adds one ready-made file.
    fn add_file(
        &mut self,
        file: &PutInFile,
        ready_made: &ReadyMade,
        in_policy: bool,
        decided: &Decisions,
    ) -> Result<(), Refused> {
        let line = &file.place;
        let refuse = |reason: Vec<u8>| Refused::from(line.position.refuse(reason));
        let from = Source {
            position: Some(line.position.clone()),
            in_policy,
        };
        let written = self.file_named_by(line)?;
        let found = look_up(as_path(&written)).map_err(|error| {
            let start = b"the path cannot be looked up: ";
            refuse([start, explain(&error, &written).as_slice()].concat())
        })?;
        if let Some(reason) = self.why_no_file_at(&found, decided) {
            return Err(refuse(reason));
        }
        let content = self
            .read_ready_made(ready_made, &file.source, &from)
            .map_err(|error| {
                refuse([b"the ready-made file cannot be read: ", error.as_slice()].concat())
            })?;
        let content = self.fill_in(&content).map_err(|word| {
            let start = format!("the ready-made file {} holds ", file.source);
            refuse([start.into_bytes(), word].concat())
        })?;
        // The links of an equal second line count too.
        self.add_links(&found.links, &from);
        let earlier = self
            .rules
            .get(&found.path)
            .and_then(|rules| strongest(rules));
        if let Some(earlier) = earlier.filter(|rule| rule.level == Level::PutIn) {
            if self.put_in.get(&found.path) != Some(&content) {
                let opener = position_text(earlier.from.position.as_ref());
                let reason = [
                    &opener,
                    b" puts another file in as ".as_slice(),
                    &found.path,
                ];
                return Err(refuse(reason.concat()));
            }
            return Ok(());
        }
        self.put_in.insert(found.path.clone(), content);
        self.add_rule(found.path, Rule::new(Level::PutIn, from));
        Ok(())
    }

    /// Returns why no file can be put in at what was found, and nothing when one can.
    fn why_no_file_at(&self, found: &Found, decided: &Decisions) -> Option<Vec<u8>> {
        let path = found.path.as_slice();
        if let Some(refused) = self.refused_place(path) {
            return Some(refused_reason(path, &refused));
        }
        if let Some(name) = names(path).find(|&name| name == b"_tenter" || name == b".tenter") {
            let reason: [&[u8]; 4] = [path, b" lies in a ", name, b", where no file can be put in"];
            return Some(reason.concat());
        }
        if let Some(reason) = self.why_another_line_forbids(path) {
            return Some(reason);
        }
        let around = decided.nearest(parent(path));
        let around = around.filter(|around| !found.exists && around.kind.is_readable())?;
        let opener = position_text(around.from.position.as_ref());
        let reason: [&[u8]; 5] = [
            b"there is no file ",
            path,
            b" outside, and ",
            &opener,
            b" opens the folder it would lie in, so the copy would leave an empty file there: make the file first",
        ];
        Some(reason.concat())
    }

    /// Returns why what other lines say about the path, or what lies there, leaves no room for a file.
    fn why_another_line_forbids(&self, path: &[u8]) -> Option<Vec<u8>> {
        let mut folder = parent(path);
        while folder != b"/" {
            let above = self.rules.get(folder).and_then(|rules| strongest(rules));
            if let Some(above) = above.filter(|rule| rule.level == Level::PutIn) {
                let opener = position_text(above.from.position.as_ref());
                let reason: [&[u8]; 4] = [
                    &opener,
                    b" puts a file in as ",
                    folder,
                    b", so nothing can lie in it",
                ];
                return Some(reason.concat());
            }
            folder = parent(folder);
        }
        let made = self
            .folders_to_make
            .iter()
            .find(|folder| is_covered(folder.path.as_bytes(), path));
        if let Some(made) = made {
            let opener = made_by(made.decider.as_ref());
            let reason: [&[u8]; 6] = [
                &opener,
                b" makes a folder at ",
                made.path.as_bytes(),
                b", so ",
                path,
                b" cannot be a file",
            ];
            return Some(reason.concat());
        }
        if fs::symlink_metadata(as_path(path)).is_ok_and(|about| !about.is_file()) {
            let end = b" is not an ordinary file outside, so no file can take its place";
            return Some([path, end].concat());
        }
        let is_above_a_rule = self
            .rules
            .keys()
            .any(|below| below != path && is_covered(below, path));
        let reason: [&[u8]; 3] = [
            b"another line opens or closes something in ",
            path,
            b", so it cannot be a file",
        ];
        is_above_a_rule.then(|| reason.concat())
    }

    /// Returns the content of the ready-made file with the name, as it lies there, for the line that `from` is.
    /// The error says why it cannot be read.
    fn read_ready_made(
        &mut self,
        ready_made: &ReadyMade,
        name: &str,
        from: &Source,
    ) -> Result<Vec<u8>, Vec<u8>> {
        let failed = |path: &[u8], reason: &str| [path, format!(": {reason}").as_bytes()].concat();
        let in_tenter = match ready_made {
            ReadyMade::Shipped(pack) => {
                let shipped = Collection::shipped();
                let pack = shipped.0.iter().find(|one| one.name == pack);
                let file = pack.and_then(|pack| pack.folder.iter().find(|(path, _)| *path == name));
                let missing = || failed(name.as_bytes(), "there is no such file");
                return file
                    .map(|(_, content)| content.to_vec())
                    .ok_or_else(missing);
            }
            ReadyMade::Folder(folder) => format!("{folder}/{name}").into_bytes(),
        };
        let path = join(self.input.tenter_folder.as_bytes(), &in_tenter);
        let found = look_up(as_path(&path)).map_err(|error| explain(&error, &path))?;
        for link in &found.links {
            self.used_links.push(UsedLink {
                path: link.path.clone(),
                from: from.clone(),
            });
        }
        if self.logins.iter().any(|login| login.path == found.path) {
            let reason: [&[u8]; 3] = [
                b"it is the login file ",
                &found.path,
                b", which no tent may hold",
            ];
            return Err(reason.concat());
        }
        let file = as_path(&found.path);
        // Opening a pipe would wait for a writer.
        let about = fs::symlink_metadata(file).map_err(|error| explain(&error, &found.path))?;
        if !about.is_file() {
            return Err(failed(&found.path, "it is no ordinary file"));
        }
        let content = fs::read(file).map_err(|error| explain(&error, &found.path))?;
        self.read_files.push((in_tenter, content.clone()));
        Ok(content)
    }

    /// Returns the content with its words filled in. The error says which word the tent has nothing for.
    fn fill_in(&self, content: &[u8]) -> Result<Vec<u8>, Vec<u8>> {
        let holds = |word: &[u8]| content.windows(word.len()).any(|part| part == word);
        let mut words: Vec<(Vec<u8>, Vec<u8>)> = Vec::new();
        if holds(REPOSITORY_WORD) {
            let top = top_folder(self.input.start_folder.as_path());
            words.push((
                REPOSITORY_WORD.to_vec(),
                top.as_os_str().as_bytes().to_vec(),
            ));
        }
        if holds(FALSE_KEY_WORD.as_bytes()) {
            if !self.entries.iter().any(|entry| entry.rules.login.is_some()) {
                let reason = format!("{FALSE_KEY_WORD}, and no address in this tent has a login");
                return Err(reason.into_bytes());
            }
            words.push((FALSE_KEY_WORD.into(), self.input.false_key.to_vec()));
        }
        for (word, name) in via_words(content) {
            let entry = self.entries.iter().find(|entry| {
                entry.rules.trust.is_none()
                    && entry.rules.variable.as_ref().map(String::as_bytes) == Some(name)
            });
            let Some(entry) = entry else {
                let end = b", and no address in this tent has that name under via";
                return Err([word, end].concat());
            };
            words.push((word.to_vec(), entry.local_address()));
        }
        Ok(replace_words(content, &words))
    }
}

/// Returns each word in the content that stands for the address of a variable, with the name of the variable.
fn via_words(content: &[u8]) -> Vec<(&[u8], &[u8])> {
    let mut words = Vec::new();
    let mut at = 0;
    while at < content.len() {
        let rest = &content[at..];
        let end = rest
            .starts_with(VIA_START)
            .then(|| rest.iter().position(|&byte| byte == b'}'))
            .flatten();
        match end {
            Some(end) => {
                words.push((&rest[..=end], &rest[VIA_START.len()..end]));
                at += end + 1;
            }
            None => at += 1,
        }
    }
    words
}

/// Returns the content with each word replaced, going through it once.
fn replace_words(content: &[u8], words: &[(Vec<u8>, Vec<u8>)]) -> Vec<u8> {
    let mut replaced = Vec::new();
    let mut rest = content;
    while let Some((&first, after)) = rest.split_first() {
        match words.iter().find(|(word, _)| rest.starts_with(word)) {
            Some((word, with)) => {
                replaced.extend_from_slice(with);
                rest = &rest[word.len()..];
            }
            None => {
                replaced.push(first);
                rest = after;
            }
        }
    }
    replaced
}

/// Returns the line that a folder is made for as `file:line`.
pub fn made_by(position: Option<&finished::Position>) -> Vec<u8> {
    match position {
        Some(position) => {
            let line = format!(":{}", position.line);
            [position.file.as_bytes(), line.as_bytes()].concat()
        }
        None => position_text(None),
    }
}
