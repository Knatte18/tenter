//! Carries out a command that changes the project's files, once it is known that it can change every file it would.
//! Such a command is refused whole, so that it never stops halfway.

use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::sync::Arc;

use super::commands::on_input;
use super::covers::split_zero;
use super::left_out::{IN_REPOSITORY, LeftOut, needs_filter};
use super::links::{FileAndTarget, LINK_MODE, StoredLink, links_on_disk, read_entry};
use super::pathspecs::{Pathspec, read_pathspec, written_of};
use super::reach::{Reach, TentPlaces};
use super::request::{LONGEST_ARGUMENTS, Taken, argument_size};
use super::rooms::{Done, Room, Unanswered};
use super::selection::in_groups;
use super::settings::Purpose;
use crate::doors::door::waiting::Ends;
use crate::doors::git_door::shim::request::Request;
use crate::doors::git_door::table::Work;
use crate::finished::Kind;
use crate::list::is_covered;
use crate::look_up::{as_path, clean, join, name_of, parent};

/// What git writes for the mode of a submodule.
const SUBMODULE_MODE: &[u8] = b"160000";

/// The words of a refusal of a command that needs a commit before the first one.
pub(super) const NO_COMMIT_YET: &[u8] =
    b"the checked-out branch has no commit yet: nothing was changed";

/// The input of git, and its last arguments.
type Given = (Vec<u8>, Vec<Vec<u8>>);

/// What a command would change, by paths as seen from the top folder.
#[derive(Default)]
pub(super) struct Planned {
    /// The files and folders that are replaced or removed.
    pub(super) changed: BTreeSet<Vec<u8>>,
    /// Those of them that git would write the content of.
    pub(super) written: BTreeSet<Vec<u8>>,
    /// The name of the object that git would write to each of these.
    pub(super) objects: BTreeMap<Vec<u8>, Vec<u8>>,
    /// The links that git would make, at their new places.
    pub(super) links: BTreeSet<StoredLink>,
    /// The links on the disk that git would move, at their new places.
    pub(super) disk_links: BTreeSet<FileAndTarget>,
    /// The places of those in `links` at which the disk has something else than a link after the command.
    pub(super) not_on_disk: BTreeSet<Vec<u8>>,
    /// The submodules that the command may not touch, such as one that would come or go.
    submodules: BTreeSet<Vec<u8>>,
    /// The full paths that stay where they are when a folder around them is removed.
    kept: BTreeSet<Vec<u8>>,
}

impl Planned {
    /// Adds the files that differ from where they get their content, by what git told in its raw form.
    fn add_differences(&mut self, output: &[u8], restoring: Restoring) {
        for one in differences(output) {
            // Git writes nothing in the folder of a submodule, so another commit that is checked out there
            // does not count. A commit in the index that would change is asked about apart.
            if restoring.writes_files && one.stays_submodule {
                continue;
            }
            let is_missing_there = restoring.tree.is_some() && one.status == b'A';
            if one.is_submodule {
                self.submodules.insert(one.file.to_vec());
            } else if restoring.writes_files && (!is_missing_there || restoring.removes) {
                self.changed.insert(one.file.to_vec());
                if !is_missing_there {
                    self.written.insert(one.file.to_vec());
                    self.add_object(one.file, one.id, one.is_link);
                }
            }
        }
    }

    /// Adds the object that git would write to the file, which can be a link.
    fn add_object(&mut self, file: &[u8], id: &[u8], is_link: bool) {
        // Git writes only zeros where a file has no one object, as during a conflict.
        if id.iter().any(|&digit| digit != b'0') {
            self.objects.insert(file.to_vec(), id.to_vec());
        }
        if is_link {
            self.links.insert(StoredLink {
                file: file.to_vec(),
                id: id.to_vec(),
            });
        }
    }

    /// Adds what the other command would change.
    pub fn add(&mut self, other: Self) {
        self.changed.extend(other.changed);
        self.written.extend(other.written);
        self.objects.extend(other.objects);
        self.links.extend(other.links);
        self.disk_links.extend(other.disk_links);
        self.not_on_disk.extend(other.not_on_disk);
        self.submodules.extend(other.submodules);
        self.kept.extend(other.kept);
    }
}

/// One line of what git tells about files that differ.
struct Difference<'a> {
    /// Git's letter for how the file differs.
    status: u8,
    is_submodule: bool,
    /// Whether it is a submodule on both sides of the difference.
    stays_submodule: bool,
    /// The object that the file has where the content comes from.
    id: &'a [u8],
    /// Whether the file is a link there.
    is_link: bool,
    file: &'a [u8],
}

/// What a command that gives files their content from somewhere does.
#[derive(Clone, Copy)]
struct Restoring<'a> {
    /// The commit that the content comes from. Without one, it comes from the index.
    tree: Option<&'a str>,
    /// Whether the project's files change, and not only the index.
    writes_files: bool,
    /// Whether a file that the commit lacks is removed.
    removes: bool,
}

impl<'a> Restoring<'a> {
    /// Returns what gives the project all the files of the commit or tree, and no others.
    fn all_from(tree: &'a str) -> Self {
        Self {
            tree: Some(tree),
            writes_files: true,
            removes: true,
        }
    }
}

impl Room {
    /// Does what the request asks for with the project's files.
    /// It refuses a command that would change a file which this tent or one of the others holds in place,
    /// one in another repository, and one that needs a filter. It also refuses one that would make a link that leads out,
    /// and one that would write a content the repository lacks.
    pub(super) fn change_files(
        &mut self,
        taken: &Taken,
        others: &[TentPlaces],
        ends: &Ends,
    ) -> Result<Done, Vec<u8>> {
        let (request, work) = (taken.request(), taken.command().work);
        let fewest = match work {
            Work::Move => 2,
            Work::Clean => 0,
            _ => 1,
        };
        let only_shows = work == Work::Clean && request.has("--dry-run");
        if request.paths.len() < fewest || only_shows {
            // Git says itself what is missing.
            let given = (Vec::new(), as_arguments(request));
            return self.run_on_files(taken, Purpose::Question, None, given, ends);
        }
        let source = match &request.source {
            Some(written) => Some(self.commit_id(written.as_bytes(), ends)?),
            // Git would read HEAD itself, and the branch can have moved by then.
            None if work == Work::Unstage || work == Work::Restore && request.has("--staged") => {
                self.head_id(ends)?
            }
            None => None,
        };
        // Without the name of a commit, git would read HEAD itself, and one can have come there by then.
        if work == Work::Restore && request.has("--staged") && source.is_none() {
            return Err(NO_COMMIT_YET.to_vec());
        }
        let planned = match work {
            Work::Move => self.plan_move(request).map_err(Unanswered::from),
            Work::Remove => self.plan_removal(request, ends),
            Work::Clean => self.plan_cleaning(request, ends),
            _ => self.plan_restoring(taken, source.as_deref(), ends),
        };
        let planned = match planned {
            Ok(planned) => planned,
            Err(unanswered) => return self.answer_unplanned(unanswered),
        };
        self.refuse_unchangeable(taken, &planned, source.as_deref(), others, ends)?;
        let given = self.paths_for_git(request, work)?;
        self.run_on_files(taken, Purpose::TheCommandOnFiles, source, given, ends)
    }

    /// Returns the input and the arguments that give git the paths of the request.
    fn paths_for_git(&self, request: &Request, work: Work) -> Result<Given, Vec<u8>> {
        // Below the top folder, git rm takes the folder itself for a path, and then no others from its input.
        let is_removal_below = work == Work::Remove && self.folder.as_bytes() != self.top();
        if !matches!(work, Work::Move | Work::Clean) && !is_removal_below {
            let paths = request.paths.iter().map(|one| one.as_bytes().to_vec());
            return Ok(on_input(&paths.collect::<Vec<_>>()));
        }
        let sizes = request
            .paths
            .iter()
            .map(|one| argument_size(one.as_bytes()));
        if sizes.sum::<usize>() > LONGEST_ARGUMENTS {
            // The other commands get their paths as arguments wherever git is started.
            let advice = if is_removal_below {
                ", or start git in the top folder of the repository"
            } else {
                ""
            };
            return Err(format!(
                "the paths take more than {LONGEST_ARGUMENTS} bytes: name fewer files at once{advice}"
            )
            .into_bytes());
        }
        Ok((Vec::new(), as_arguments(request)))
    }

    /// Runs git for the request, with the options and the commit in front of the arguments in `given`,
    /// which also holds the input.
    fn run_on_files(
        &mut self,
        taken: &Taken,
        purpose: Purpose,
        source: Option<String>,
        (input, paths): Given,
        ends: &Ends,
    ) -> Result<Done, Vec<u8>> {
        let command = taken.command();
        let mut arguments = vec![command.name.as_bytes().to_vec()];
        let options = taken.request().options.iter();
        arguments.extend(options.map(|option| option.clone().into_bytes()));
        arguments.extend(source.map(|commit| match command.work {
            Work::Restore => format!("--source={commit}").into_bytes(),
            _ => commit.into_bytes(),
        }));
        arguments.extend(paths);
        let mut run = self.git(purpose, arguments);
        run.input = input;
        self.run_own(taken, run, &LeftOut::default(), ends)
    }

    /// Returns the full name of the commit, or other object with files, that the agent wrote the name of.
    pub(super) fn commit_id(&mut self, written: &[u8], ends: &Ends) -> Result<String, Vec<u8>> {
        let found = self.find_id(written, ends)?;
        found.ok_or_else(|| names_no_commit(written))
    }

    /// Returns the full name of the object that is written so, and nothing when git says that there is none.
    pub(super) fn find_id(
        &mut self,
        written: &[u8],
        ends: &Ends,
    ) -> Result<Option<String>, Vec<u8>> {
        const NONE_FOUND: u8 = 1;
        const NO_NAME: u8 = 128;
        let words = ["rev-parse", "--verify", "--quiet", "--end-of-options"];
        let words = words.into_iter().map(str::as_bytes).chain([written]);
        let question = self.git(Purpose::Question, words);
        let done = self.ask(question, &[NONE_FOUND, NO_NAME], ends)?;
        let id = String::from_utf8_lossy(done.output.trim_ascii()).into_owned();
        let is_id = !id.is_empty() && id.bytes().all(|byte| byte.is_ascii_hexdigit());
        Ok((done.code == 0 && is_id).then_some(id))
    }

    /// Returns what a removal of the paths changes.
    fn plan_removal(&mut self, request: &Request, ends: &Ends) -> Result<Planned, Unanswered> {
        let question = ["ls-files", "-z", "--full-name", "--cached", "--"];
        let files: BTreeSet<Vec<u8>> = self
            .ask_for_paths(&question, request, ends)?
            .iter()
            .flat_map(|output| split_zero(output))
            .map(<[u8]>::to_vec)
            .collect();
        let mut planned = Planned::default();
        for file in files {
            if self.submodules.contains(&self.in_checkout(&file)) {
                planned.submodules.insert(file);
            } else if !request.has("--cached") {
                planned.changed.insert(file);
            }
        }
        Ok(planned)
    }

    /// Returns which files that git does not know a cleaning removes.
    fn plan_cleaning(&mut self, request: &Request, ends: &Ends) -> Result<Planned, Unanswered> {
        let mut question = vec!["ls-files", "-z", "--full-name", "--others"];
        question.push("--exclude-standard");
        let (mut planned, answers) = if request.paths.is_empty() {
            // Git then leaves a folder alone that holds only such files.
            question.extend(["--directory", "--"]);
            let answer = self.ask_about(&question, &[b"."], &[], ends)?.output;
            (Planned::default(), vec![answer])
        } else {
            question.push("--");
            let answers = self.ask_for_paths(&question, request, ends)?;
            (self.plan_whole_folders(request, ends)?, answers)
        };
        let files = answers.iter().flat_map(|output| split_zero(output));
        planned.changed.extend(
            // A slash ends the name of a folder and of another repository, which both stay.
            files
                .filter(|file| !file.ends_with(b"/"))
                .map(<[u8]>::to_vec),
        );
        Ok(planned)
    }

    /// Returns the folders without any file that git knows, which a cleaning of the paths removes whole,
    /// and what git ignores, which stays in them.
    fn plan_whole_folders(
        &mut self,
        request: &Request,
        ends: &Ends,
    ) -> Result<Planned, Unanswered> {
        let mut question = vec!["ls-files", "-z", "--full-name", "--others"];
        question.extend(["--exclude-standard", "--directory", "--"]);
        let mut planned = Planned::default();
        for output in self.ask_for_paths(&question, request, ends)? {
            let folders = split_zero(&output)
                .into_iter()
                .filter_map(|name| name.strip_suffix(b"/"));
            planned.changed.extend(folders.map(<[u8]>::to_vec));
        }
        question.insert(question.len() - 1, "--ignored");
        let ignored = self.ask_about(&question, &[b":/"], &[], ends)?.output;
        for name in split_zero(&ignored) {
            let name = name.strip_suffix(b"/").unwrap_or(name);
            planned.kept.insert(self.in_checkout(name));
        }
        Ok(planned)
    }

    /// Returns what changes when the files go from those of the tree or commit `now` to those of `target`.
    /// A submodule that has another commit in both stays as it is, and one that comes or goes counts.
    pub(super) fn plan_between(
        &mut self,
        target: &str,
        now: &str,
        ends: &Ends,
    ) -> Result<Planned, Unanswered> {
        let mut question = vec!["diff-tree", "-r", "--ignore-submodules=dirty"];
        question.extend(["--raw", "-z", "--no-relative", "--no-renames", target, now]);
        let question = self.git(Purpose::Question, question);
        let done = self.question(question, &[], ends)?;
        let mut planned = Planned::default();
        planned.add_differences(&done.output, Restoring::all_from(target));
        Ok(planned)
    }

    /// Returns what changes when every file that git knows gets the content of the commit, whatever it holds now.
    pub(super) fn plan_overwriting(
        &mut self,
        target: &str,
        ends: &Ends,
    ) -> Result<Planned, Unanswered> {
        let everything = Request::default();
        let mut planned = self.ask_differences(Restoring::all_from(target), &everything, ends)?;
        let unseen = self.plan_unseen(&everything, Some(target), ends)?;
        planned.add(unseen);
        Ok(planned)
    }

    /// Returns what changes when only the index gets the content of the commit: the submodules that come or go.
    pub(super) fn plan_unstaging(
        &mut self,
        target: &str,
        ends: &Ends,
    ) -> Result<Planned, Unanswered> {
        let mut question = vec!["diff-index", "--cached", "--ignore-submodules=dirty"];
        question.extend(["--raw", "-z", "--no-relative", "--no-renames", target]);
        let question = self.git(Purpose::Question, question);
        let done = self.question(question, &[], ends)?;
        let differing = differences(&done.output).into_iter();
        let mut planned = Planned::default();
        planned.submodules.extend(
            differing
                .filter(|one| one.is_submodule && !one.stays_submodule)
                .map(|one| one.file.to_vec()),
        );
        Ok(planned)
    }

    /// Returns what a move changes, and refuses one with a path outside the checkout or behind a link.
    /// The request must have two paths or more.
    fn plan_move(&self, request: &Request) -> Result<Planned, Vec<u8>> {
        let full = |path: &[u8]| {
            let path = if path.starts_with(b"/") {
                path.to_vec()
            } else {
                join(self.folder.as_bytes(), path)
            };
            clean(&path).into_os_string().into_encoded_bytes()
        };
        let mut paths: Vec<Vec<u8>> = request
            .paths
            .iter()
            .map(|one| full(one.as_bytes()))
            .collect();
        // Git locks the index before it looks at the paths, so it cannot be asked to refuse this.
        let mut both = paths.iter().zip(&request.paths);
        if let Some((_, one)) = both.find(|(path, _)| !is_covered(path, self.top())) {
            let reason = b" is outside repository: nothing was changed";
            return Err([one.as_bytes(), reason].concat());
        }
        // Through a link, the place that git moves to can lie anywhere.
        for (path, one) in paths.iter().zip(&request.paths) {
            let written = one.as_bytes();
            if written.ends_with(b"/") || written.ends_with(b"/.") {
                // With a slash after its name, a link counts as the folder that it leads to.
                self.refuse_link_before(&join(path, b"in"), written)?;
            } else {
                self.refuse_link_before(path, written)?;
            }
        }
        let to = paths.pop().expect("a move has two paths or more");
        let is_folder = fs::symlink_metadata(as_path(&to)).is_ok_and(|about| about.is_dir());
        let mut planned = Planned::default();
        let write_place = |path: &[u8]| {
            let place = self.list.decide(path);
            place.filter(|place| place.kind == Kind::Write)
        };
        for (from, one) in paths.into_iter().zip(&request.paths) {
            let new = if is_folder {
                join(&to, name_of(&from))
            } else {
                to.clone()
            };
            // Each place that is open for writing is a mount of its own in the room, and a rename cannot cross mounts.
            if let (Some(old_place), Some(new_place)) = (write_place(&from), write_place(&new))
                && old_place.path.as_bytes() != new_place.path.as_bytes()
            {
                let reason = b" and where it would go lie in folders that the policy opens apart: \
                    nothing was changed";
                return Err([one.as_bytes(), reason].concat());
            }
            self.add_moved(&mut planned, &from, &new)?;
        }
        Ok(planned)
    }

    /// Adds what a move of the full path `from` to the full path `new` changes and makes.
    fn add_moved(&self, planned: &mut Planned, from: &[u8], new: &[u8]) -> Result<(), Vec<u8>> {
        // Git renames what lies on the disk, and the index need not know it.
        for (path, target) in links_on_disk(from)? {
            let moved = [new, &path[from.len()..]].concat();
            let moved = self.seen_from_top(&moved).to_vec();
            planned.disk_links.insert((moved, target));
            planned.changed.insert(self.seen_from_top(&path).to_vec());
        }
        let [from, new] = [from, new].map(|path| self.seen_from_top(path).to_vec());
        for link in &self.links {
            let Some(below) = link.file.strip_prefix(from.as_slice()) else {
                continue;
            };
            if !below.is_empty() && !below.starts_with(b"/") {
                continue;
            }
            let file = [&new, below].concat();
            let on_disk = fs::symlink_metadata(as_path(&self.in_checkout(&link.file)));
            if on_disk.is_ok_and(|about| !about.is_symlink()) {
                planned.not_on_disk.insert(file.clone());
            }
            let id = link.id.clone();
            planned.links.insert(StoredLink { file, id });
        }
        planned.changed.extend([from, new]);
        Ok(())
    }

    /// Returns what a command changes that gives files their content from the index or a commit.
    fn plan_restoring(
        &mut self,
        taken: &Taken,
        source: Option<&str>,
        ends: &Ends,
    ) -> Result<Planned, Unanswered> {
        let request = taken.request();
        let restoring = match taken.command().work {
            Work::Unstage => Restoring {
                tree: source.or(Some("HEAD")),
                writes_files: false,
                removes: false,
            },
            Work::CheckOut => Restoring {
                tree: source,
                writes_files: true,
                removes: false,
            },
            _ => Restoring {
                tree: source,
                writes_files: request.has("--worktree") || !request.has("--staged"),
                removes: true,
            },
        };
        // Before the first commit, the index can only lose files.
        if restoring.tree == Some("HEAD") && self.head(ends)?.is_empty() {
            return Ok(Planned::default());
        }
        let mut planned = self.ask_differences(restoring, request, ends)?;
        if restoring.writes_files {
            if restoring.tree.is_some() {
                // The commit of a submodule in the index can differ where its folder does not.
                let in_index = Restoring {
                    writes_files: false,
                    ..restoring
                };
                let in_index = self.ask_differences(in_index, request, ends)?;
                planned.submodules.extend(in_index.submodules);
            }
            let unseen = self.plan_unseen(request, restoring.tree, ends)?;
            planned.add(unseen);
        }
        Ok(planned)
    }

    /// Returns what a command writes among the files that git does not compare with what it knows.
    /// Their content comes from the commit or tree, or from the index without one.
    fn plan_unseen(
        &mut self,
        request: &Request,
        tree: Option<&str>,
        ends: &Ends,
    ) -> Result<Planned, Unanswered> {
        let unseen: BTreeSet<Vec<u8>> = self.ask_unseen(request, ends)?.into_iter().collect();
        if unseen.is_empty() {
            return Ok(Planned::default());
        }
        let (printed, at) = match tree {
            Some(tree) => (self.entries_in_tree(tree, ends)?, 2),
            None => {
                let mut question = self.git(Purpose::Question, ["ls-files", "-z", "--stage"]);
                question.folder = Some(as_path(self.top()).to_path_buf());
                (self.question(question, &[], ends)?.output, 1)
            }
        };
        let mut planned = Planned::default();
        for entry in split_zero(&printed) {
            if let Some(entry) = read_entry(entry, at)
                && unseen.contains(entry.file)
            {
                planned.add_object(entry.file, entry.id, entry.mode == LINK_MODE);
            }
        }
        planned.changed.clone_from(&unseen);
        planned.written = unseen;
        Ok(planned)
    }

    /// Returns what differs from where the content comes from.
    /// A file counts also when only its time is not as git noted it, since git then writes it anew.
    fn ask_differences(
        &mut self,
        restoring: Restoring,
        request: &Request,
        ends: &Ends,
    ) -> Result<Planned, Unanswered> {
        let mut question = match restoring.tree {
            None => vec!["diff-files"],
            Some(_) => vec!["diff-index"],
        };
        if !restoring.writes_files {
            question.push("--cached");
        }
        // Git would start another git to look for changes inside a submodule.
        // With "all" it would also leave out a file that stands in the place of one.
        question.push("--ignore-submodules=dirty");
        question.extend(["--raw", "-z", "--no-relative", "--no-renames"]);
        question.extend(restoring.tree);
        question.push("--");
        let mut planned = Planned::default();
        for output in self.ask_for_paths(&question, request, ends)? {
            planned.add_differences(&output, restoring);
        }
        Ok(planned)
    }

    /// Returns the files that git does not compare with what it knows: those that the user has told it
    /// to take for unchanged, and those that are closed.
    fn ask_unseen(&mut self, request: &Request, ends: &Ends) -> Result<Vec<Vec<u8>>, Unanswered> {
        let question = ["ls-files", "-z", "-v", "--full-name", "--cached", "--"];
        let mut unseen = Vec::new();
        for output in self.ask_for_paths(&question, request, ends)? {
            for entry in split_zero(&output) {
                // Each file stands after a letter and a space.
                let [tag, b' ', file @ ..] = entry else {
                    continue;
                };
                let path = self.in_checkout(file);
                let is_known = !self.submodules.contains(&path);
                if is_known && (tag.is_ascii_lowercase() || self.closed_around(&path).is_some()) {
                    unseen.push(file.to_vec());
                }
            }
        }
        Ok(unseen)
    }

    /// Asks git the question about the paths of the request, and returns each answer.
    fn ask_for_paths(
        &mut self,
        question: &[&str],
        request: &Request,
        ends: &Ends,
    ) -> Result<Vec<Vec<u8>>, Unanswered> {
        let (excluding, mut asked): (Vec<Pathspec>, Vec<Pathspec>) = request
            .paths
            .iter()
            .map(|path| read_pathspec(path.as_bytes()))
            .partition(|spec| spec.excludes);
        if asked.is_empty() {
            asked = vec![read_pathspec(b":/")];
        }
        let mut answers = Vec::new();
        for group in in_groups(&written_of(&asked)) {
            answers.push(self.ask_about(question, group, &excluding, ends)?.output);
        }
        Ok(answers)
    }

    /// Refuses the command when it would change a file that is held in place, make a link that leads out,
    /// or write a file that needs a filter or whose content the repository lacks.
    /// `source` is the commit or tree that the content comes from, when it is not the index.
    pub(super) fn refuse_unchangeable(
        &mut self,
        taken: &Taken,
        planned: &Planned,
        source: Option<&str>,
        others: &[TentPlaces],
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        let name = taken.command().name;
        self.judge(taken, planned, others)?;
        self.refuse_missing_objects(name, &planned.objects, ends)?;
        self.refuse_made_links(name, planned, ends)?;
        self.refuse_filtered(taken, &planned.written, source, ends)
    }

    /// Refuses the command when something that it would change is held in place.
    fn judge(
        &self,
        taken: &Taken,
        planned: &Planned,
        others: &[TentPlaces],
    ) -> Result<(), Vec<u8>> {
        if let Some(submodule) = planned.submodules.first() {
            return Err(refusal(taken, submodule, submodule, IN_REPOSITORY));
        }
        let list = Arc::clone(&self.list);
        let reach = Reach::new(&list.places, others);
        // The folders that are known to be real ones, so that each is looked at once.
        let mut folders = BTreeSet::new();
        for file in &planned.changed {
            let mut path = self.in_checkout(file);
            if let Some(blocking) = self.blocking_before(&path, &mut folders) {
                if !planned.written.contains(file) {
                    self.refuse_link_before(&path, file)?;
                }
                // Git makes a folder in the place of what stands in the way.
                path = blocking;
            }
            let held = self
                .repository_at(&path, &planned.kept)
                .or_else(|| reach.held_by(&path, &planned.kept));
            if let Some((held, reason)) = held {
                return Err(refusal(taken, file, self.seen_from_top(&held), &reason));
            }
        }
        Ok(())
    }

    /// Returns the path of the other repository that lies around the full path, at it or below it,
    /// with the words for that. One below the path does not count when it is among `kept`.
    fn repository_at(&self, path: &[u8], kept: &BTreeSet<Vec<u8>>) -> Option<(Vec<u8>, Vec<u8>)> {
        let covers = self.covers.iter().map(|cover| cover.path.as_bytes());
        let mut others = covers.chain(self.submodules.iter().map(Vec::as_slice));
        let found = others.find(|other| {
            is_covered(path, other) || is_covered(other, path) && !stays(kept, other)
        })?;
        Some((found.to_vec(), IN_REPOSITORY.to_vec()))
    }

    /// Returns the outermost path between the top folder and the full path that is there and is no folder.
    /// It passes over `folders`, and adds those that it finds.
    fn blocking_before(&self, path: &[u8], folders: &mut BTreeSet<Vec<u8>>) -> Option<Vec<u8>> {
        let mut above = Vec::new();
        let mut folder = parent(path);
        while folder != self.top() && is_covered(folder, self.top()) && !folders.contains(folder) {
            above.push(folder);
            folder = parent(folder);
        }
        for folder in above.into_iter().rev() {
            match fs::symlink_metadata(as_path(folder)) {
                Ok(about) if about.is_dir() => {
                    folders.insert(folder.to_vec());
                }
                Ok(_) => return Some(folder.to_vec()),
                Err(_) => return None,
            }
        }
        None
    }

    /// Refuses a full path in the checkout that leads through a link. The refusal calls it `named`.
    fn refuse_link_before(&self, path: &[u8], named: &[u8]) -> Result<(), Vec<u8>> {
        let blocking = self.blocking_before(path, &mut BTreeSet::new());
        let is_link = |path: &Vec<u8>| {
            fs::symlink_metadata(as_path(path)).is_ok_and(|about| about.is_symlink())
        };
        match blocking.filter(is_link) {
            Some(link) => Err([
                named,
                b" lies behind the link ",
                self.seen_from_top(&link),
                b", and git through the door follows none: nothing was changed",
            ]
            .concat()),
            None => Ok(()),
        }
    }

    /// Refuses the command when git would write a file that needs a filter, by the attributes that are there now
    /// or by those that the command brings back.
    fn refuse_filtered(
        &mut self,
        taken: &Taken,
        written: &BTreeSet<Vec<u8>>,
        source: Option<&str>,
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        if written.is_empty() {
            return Ok(());
        }
        let files: Vec<u8> = written
            .iter()
            .flat_map(|file| [file.as_slice(), b"\0"].concat())
            .collect();
        let from_source = source.map(|commit| format!("--source={commit}"));
        for from in [None, Some("--cached"), from_source.as_deref()] {
            let filtered = self.ask_filters(from, files.clone(), ends)?;
            if let Some((file, filter)) = filtered.first() {
                return Err(refusal(taken, file, file, &needs_filter(filter)));
            }
        }
        Ok(())
    }
}

/// Returns the words for a name that the agent wrote and that names no commit.
pub(super) fn names_no_commit(written: &[u8]) -> Vec<u8> {
    [written, b" names no commit in this repository"].concat()
}

/// Reports whether the full path is one of `kept`, or lies in one of them.
pub(super) fn stays(kept: &BTreeSet<Vec<u8>>, path: &[u8]) -> bool {
    kept.iter().any(|one| is_covered(path, one))
}

/// Returns the arguments that give git the paths, so that none of them counts as an option.
fn as_arguments(request: &Request) -> Vec<Vec<u8>> {
    let paths = request.paths.iter().map(|path| path.as_bytes().to_vec());
    [b"--".to_vec()].into_iter().chain(paths).collect()
}

/// Returns what git told in its raw form about files that differ.
fn differences(output: &[u8]) -> Vec<Difference<'_>> {
    let texts = split_zero(output);
    let pairs = texts.as_chunks::<2>().0.iter();
    pairs
        .map(|&[about, file]| {
            // The two modes stand first, after a colon, and then the two objects.
            let mut words = about.split(|&byte| byte == b' ' || byte == b':').skip(1);
            let [old_mode, new_mode, id] =
                std::array::from_fn(|_| words.next().unwrap_or_default());
            let was_submodule = old_mode == SUBMODULE_MODE;
            let is_now_submodule = new_mode == SUBMODULE_MODE;
            Difference {
                status: about.last().copied().unwrap_or_default(),
                is_submodule: was_submodule || is_now_submodule,
                stays_submodule: was_submodule && is_now_submodule,
                id,
                is_link: old_mode == LINK_MODE,
                file,
            }
        })
        .collect()
}

/// Returns the refusal of a command that would change the file, since `held` is as the reason says.
fn refusal(taken: &Taken, file: &[u8], held: &[u8], reason: &[u8]) -> Vec<u8> {
    let start = format!("git {} would change ", taken.command().name);
    let that: [&[u8]; 3] = if file == held {
        [b", which is ", b"", b""]
    } else {
        [b", and ", held, b" is "]
    };
    [
        start.as_bytes(),
        file,
        &that.concat(),
        reason,
        b": nothing was changed",
    ]
    .concat()
}
