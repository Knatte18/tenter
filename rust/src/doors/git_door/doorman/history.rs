//! Carries out the commands that work with branches, tags and commits.
//! One that would change files is refused whole when it cannot change them all, so that it never stops halfway.

use super::changes::{NO_COMMIT_YET, Planned, names_no_commit};
use super::commands::MOST_PASSED_ON;
use super::left_out::LeftOut;
use super::reach::TentPlaces;
use super::request::Taken;
use super::rooms::{Done, Judged, MESSAGE_FILE, MOST_ANSWERED, Room, Unanswered};
use super::settings::Purpose;
use super::your_settings::Reader;
use crate::doors::door::waiting::Ends;
use crate::doors::git_door::shim::request::Request;
use crate::doors::git_door::table::Work;
use crate::escape;

/// What the full names of branches and tags begin with.
pub(super) const BRANCHES: &str = "refs/heads/";
const TAGS: &str = "refs/tags/";
const REMOTE_BRANCHES: &str = "refs/remotes/";

/// The exit code of git for a question that is answered with no.
const NO: u8 = 1;

/// The exit code of git when it gives up.
const GIVEN_UP: u8 = 128;

/// The git that does a command, what it changes, and what has to follow it.
struct Step {
    /// The arguments without the name of git.
    arguments: Vec<Vec<u8>>,
    purpose: Purpose,
    planned: Planned,
    /// The commit or tree that the files get their content from.
    tree: Option<String>,
    /// The full names of the branches and tags that it makes.
    new_names: Vec<Vec<u8>>,
    /// The branch that git reads again by its name.
    judged: Option<Judged>,
    /// Whether another git then has to end a pick that is under way.
    ends_pick: bool,
}

impl Step {
    /// Returns a git that changes nothing but the git folder.
    fn in_git_folder(arguments: Vec<Vec<u8>>) -> Self {
        Self {
            arguments,
            purpose: Purpose::TheCommand,
            planned: Planned::default(),
            tree: None,
            new_names: Vec::new(),
            judged: None,
            ends_pick: false,
        }
    }

    /// Returns a git that also changes the files that are planned, which it takes from the commit or tree.
    fn on_files(arguments: Vec<Vec<u8>>, planned: Planned, tree: Option<String>) -> Self {
        Self {
            purpose: Purpose::TheCommandOnBoth,
            planned,
            tree,
            ..Self::in_git_folder(arguments)
        }
    }
}

/// Where the agent goes from the commit that is checked out.
enum Target {
    /// The branch with this short name.
    Branch(Vec<u8>),
    /// The commit with this full name.
    Commit(String),
    /// The commit of a branch that only a remote has.
    OfRemote(String),
}

impl Room {
    /// Does what the request asks for with the branches, the tags and the commits of the repository.
    pub(super) fn change_history(
        &mut self,
        yours: &Reader,
        taken: &Taken,
        others: &[TentPlaces],
        ends: &Ends,
    ) -> Result<Done, Vec<u8>> {
        let (request, command) = (taken.request(), taken.command());
        // Git brings no such changes back when a branch or tag is all that it makes.
        if !matches!(command.work, Work::Branch | Work::Tag) {
            self.refuse_set_aside_changes()?;
        }
        let step = match command.work {
            Work::Reset => self.plan_reset(taken, ends),
            Work::GoTo => self.plan_going(taken, ends),
            Work::Branch | Work::Tag => self.plan_new_name(taken, ends),
            Work::Merge => self.plan_merge(taken, ends),
            _ => self.plan_pick(taken, ends),
        };
        let mut step = match step {
            Ok(step) => step,
            Err(unanswered) => return self.answer_unplanned(unanswered),
        };
        // Only these leave what lies outside a sparse checkout unwritten: a merge and the others can need it.
        if matches!(command.work, Work::GoTo | Work::Reset) {
            self.leave_out_sparse(&mut step.planned, ends)?;
        }
        self.refuse_unchangeable(taken, &step.planned, step.tree.as_deref(), others, ends)?;
        if let (Work::Pick | Work::Revert, Some(tree)) = (command.work, &step.tree) {
            self.refuse_links_in_tree(command.name, tree, ends)?;
        }
        let needs_name = match command.work {
            Work::Tag => request.message.is_some(),
            _ => command.has_author() && !request.has("--no-commit") && !request.has("--quit"),
        };
        let mut run = self.git(step.purpose, step.arguments);
        match self.identity(yours) {
            Ok(identity) => run.environment.extend(identity),
            Err(words) if needs_name => return Err(words),
            // Git notes who moved a branch, and does without a name there.
            Err(_) => {}
        }
        run.new_names = step.new_names;
        run.judged.clone_from(&step.judged);
        run.message = request
            .message
            .as_ref()
            .map(|message| message.as_bytes().to_vec());
        let mut done = self.run_own(taken, run, &LeftOut::default(), ends)?;
        // Git ends with this code when the change does not fit, and with another when it did nothing.
        if matches!(command.work, Work::Pick | Work::Revert) && done.code == NO {
            done.errors.extend(self.ways_on());
        }
        if step.ends_pick && done.code == 0 {
            self.end_pick(&mut done, ends)?;
        }
        if let Some(judged) = step.judged.filter(|_| done.code == 0) {
            done.errors.extend(self.moved_line(&judged, ends));
        }
        Ok(done)
    }

    /// Ends a pick that is under way, also when there is none.
    /// When git fails at that, `done` gets what it said and its exit code.
    fn end_pick(&mut self, done: &mut Done, ends: &Ends) -> Result<(), Vec<u8>> {
        let mut quit = self.git(Purpose::TheCommand, ["cherry-pick", "--quit"]);
        quit.most = MOST_PASSED_ON;
        let ended = self.run(&quit, ends)?;
        if ended.code != 0 {
            let said = self.without_closed_folders(&ended.errors);
            done.errors.extend(said);
            done.code = ended.code;
        }
        Ok(())
    }

    /// Returns the line that says that the branch was moved while git went to it, and nothing when it was not.
    /// The line is safe to print.
    fn moved_line(&mut self, judged: &Judged, ends: &Ends) -> Vec<u8> {
        // The command is done, so a question without an answer changes nothing of it.
        let Ok(now) = self.find_id(&judged.name, ends) else {
            return Vec::new();
        };
        if now.as_ref() == Some(&judged.id) {
            return Vec::new();
        }
        format!(
            "tenter: {} was moved while git worked, and the files are those of {}, where it was before: \
             git status shows what differs\n",
            escape::text(&judged.name),
            judged.id
        )
        .into_bytes()
    }

    /// Returns the line that says how to go on after a commit whose change did not fit.
    fn ways_on(&self) -> Vec<u8> {
        let mut words = self.list.git_commands.iter();
        let undo = if words.any(|word| word.as_bytes() == b"reset") {
            ", or give it up with git reset --hard"
        } else {
            ""
        };
        format!("tenter: once the files are staged, go on with git commit -m <message>{undo}\n")
            .into_bytes()
    }

    /// Returns the git that moves the checked-out branch to a commit.
    fn plan_reset(&mut self, taken: &Taken, ends: &Ends) -> Result<Step, Unanswered> {
        let request = taken.request();
        let target = self.commit_or_head(request, ends)?;
        let mut arguments = start_of(taken);
        arguments.extend(target.clone().map(String::into_bytes));
        arguments.push(b"--".to_vec());
        if target.is_none() && request.has("--hard") {
            // Before the first commit, git removes what is staged. A git reset would take the files of a commit
            // that another git has made on the branch meanwhile.
            let tree = self.empty_tree(ends)?;
            let planned = self.plan_change_to(&tree, true, ends)?;
            let arguments =
                ["read-tree", "--reset", "-u", &tree].map(|word| word.as_bytes().to_vec());
            // Unlike a git reset, this leaves a pick under way.
            return Ok(Step {
                ends_pick: true,
                ..Step::on_files(arguments.into(), planned, Some(tree))
            });
        }
        let Some(target) = target.filter(|_| !request.has("--soft")) else {
            return Ok(Step::in_git_folder(arguments));
        };
        if !request.has("--hard") {
            return Ok(Step {
                planned: self.plan_unstaging(&target, ends)?,
                ..Step::in_git_folder(arguments)
            });
        }
        let planned = self.plan_change_to(&target, true, ends)?;
        Ok(Step::on_files(arguments, planned, Some(target)))
    }

    /// Returns the git that checks out a branch or a commit.
    fn plan_going(&mut self, taken: &Taken, ends: &Ends) -> Result<Step, Unanswered> {
        let (request, command) = (taken.request(), taken.command());
        let written = request.source.as_ref().map(|source| source.as_bytes());
        let is_switch = command.name == "switch";
        let mut new_name = request.new_name.as_ref().map(|name| name.as_bytes());
        let is_detached = request.has("--detach");
        let target = match written {
            Some(written) => Some(self.target_of(written, ends)?),
            None => None,
        };
        let id = match &target {
            Some(Target::Branch(branch)) => {
                let full = [BRANCHES.as_bytes(), branch].concat();
                Some(self.commit_named(&full, ends)?)
            }
            Some(Target::Commit(id) | Target::OfRemote(id)) => Some(id.clone()),
            None => self.commit_or_head(request, ends)?,
        };
        if matches!(target, Some(Target::OfRemote(_))) && !is_detached && new_name.is_none() {
            new_name = written;
        }
        let judged = match &id {
            Some(id) if new_name.is_none() && !is_detached => {
                let name = self.name_read_again(target.as_ref(), written, ends)?;
                name.map(|name| Judged {
                    name,
                    id: id.clone(),
                })
            }
            _ => None,
        };
        let mut arguments = start_of(taken);
        // Before the first commit, a new branch only renames the one without commits. A forced git would write
        // the files of a commit that another git has made on that one meanwhile.
        if !is_switch && new_name.is_some() && id.is_none() {
            arguments.retain(|one| one != b"--force");
        }
        let mut new_names = Vec::new();
        // With a start point or a "--", git refuses to make a branch during a conflict, but for a forced git checkout.
        // That one writes the files of the commit, which must then be the one that is judged.
        let writes_files = !is_switch && request.has("--force") && id.is_some();
        let is_from_here = new_name.is_some() && target.is_none() && !writes_files;
        if let Some(name) = new_name {
            new_names.push(self.full_new_name(BRANCHES, name, ends)?);
            let option = if is_switch { "-c" } else { "-b" };
            arguments.extend([option.into(), name.to_vec()]);
            let start = id.clone().filter(|_| !is_from_here);
            arguments.extend(start.map(String::into_bytes));
        } else {
            arguments.push(match (target, &id) {
                (Some(Target::Branch(branch)), _) if !is_detached => branch,
                // This leaves the checked-out branch checked out, and its commit would not.
                _ if written == Some(b"HEAD") && !is_switch && judged.is_some() => b"HEAD".to_vec(),
                (Some(_), _) if is_switch && !is_detached => {
                    return Err(b"git switch goes to a commit only with --detach: \
                        add it, or make a branch there with -c"
                        .to_vec()
                        .into());
                }
                (_, Some(id)) => id.clone().into_bytes(),
                // Git would read HEAD itself, and a commit can have come there by then.
                (_, None) => return Err(NO_COMMIT_YET.to_vec().into()),
            });
        }
        if !is_switch && !is_from_here {
            arguments.push(b"--".to_vec());
        }
        // Without a start point, git switch keeps the changes that are in no commit, also with -f.
        let is_forced = request.has("--force") && !(is_switch && is_from_here);
        let planned = match &id {
            Some(id) => self.plan_change_to(id, is_forced, ends)?,
            None => Planned::default(),
        };
        Ok(Step {
            new_names,
            judged,
            ..Step::on_files(arguments, planned, id)
        })
    }

    /// Returns the full name of the branch that git itself reads when it goes to the target without making a branch.
    /// There is none when git gets the name of a commit, or when no branch is checked out.
    fn name_read_again(
        &mut self,
        target: Option<&Target>,
        written: Option<&[u8]>,
        ends: &Ends,
    ) -> Result<Option<Vec<u8>>, Unanswered> {
        if let Some(Target::Branch(branch)) = target {
            return Ok(Some([BRANCHES.as_bytes(), branch].concat()));
        }
        if written != Some(b"HEAD") {
            return Ok(None);
        }
        let question = self.git(Purpose::Question, ["symbolic-ref", "--quiet", "HEAD"]);
        let done = self.question(question, &[NO], ends)?;
        let name = done.output.trim_ascii();
        Ok(name.starts_with(BRANCHES.as_bytes()).then(|| name.to_vec()))
    }

    /// Returns the git that makes a branch or a tag.
    fn plan_new_name(&mut self, taken: &Taken, ends: &Ends) -> Result<Step, Unanswered> {
        let request = taken.request();
        let is_tag = taken.command().work == Work::Tag;
        let name = request.new_name.as_ref().map(|name| name.as_bytes());
        let name = name.expect("a request to make a branch or tag has its name");
        let prefix = if is_tag { TAGS } else { BRANCHES };
        let full = self.full_new_name(prefix, name, ends)?;
        let mut arguments = start_of(taken);
        if request.message.is_some() && is_tag {
            arguments.push([b"--file=".as_slice(), MESSAGE_FILE].concat());
        }
        arguments.push(name.to_vec());
        if let Some(source) = &request.source {
            let id = if is_tag {
                self.commit_id(source.as_bytes(), ends)?
            } else {
                self.commit_named(source.as_bytes(), ends)?
            };
            arguments.push(id.into_bytes());
        }
        Ok(Step {
            new_names: vec![full],
            ..Step::in_git_folder(arguments)
        })
    }

    /// Returns the git that moves the checked-out branch forward, and refuses a merge that would need a commit.
    fn plan_merge(&mut self, taken: &Taken, ends: &Ends) -> Result<Step, Unanswered> {
        let source = taken.request().source.as_ref();
        let source = source.expect("a request to merge has a commit").as_bytes();
        let target = self.commit_named(source, ends)?;
        let mut arguments = start_of(taken);
        arguments.push(target.clone().into_bytes());
        let now = self.head_id(ends)?;
        if let Some(now) = &now
            && !self.is_ancestor(now, &target, ends)?
        {
            if !self.is_ancestor(&target, now, ends)? {
                return Err(
                    b"both branches have commits that the other lacks, and git merge through the door \
                        only moves a branch forward: have the merge done outside the tent"
                        .to_vec()
                        .into(),
                );
            }
            // Git says itself that there is nothing to do.
            return Ok(Step::in_git_folder(arguments));
        }
        let planned = self.plan_change_to(&target, false, ends)?;
        Ok(Step::on_files(arguments, planned, Some(target)))
    }

    /// Returns the git that makes the change of a commit once more, or takes it back.
    fn plan_pick(&mut self, taken: &Taken, ends: &Ends) -> Result<Step, Unanswered> {
        let request = taken.request();
        let is_revert = taken.command().work == Work::Revert;
        let mut arguments = start_of(taken);
        let Some(source) = &request.source else {
            return Ok(Step::in_git_folder(arguments));
        };
        let id = self.commit_named(source.as_bytes(), ends)?;
        let parent = self.only_parent(&id, ends)?;
        let ours = if request.has("--no-commit") {
            let staged = self.git(Purpose::TheCommand, ["write-tree"]);
            self.made_tree(staged, &[], ends)?.0
        } else {
            match self.head_id(ends)? {
                Some(head) => head,
                None => self.empty_tree(ends)?,
            }
        };
        let (base, theirs) = if is_revert {
            (&id, &parent)
        } else {
            (&parent, &id)
        };
        let name = taken.command().name;
        let brought = self.plan_between(theirs, base, ends)?;
        self.refuse_missing_objects(name, &brought.objects, ends)?;
        let from = format!("--merge-base={base}");
        let words = ["merge-tree", "--write-tree", "--no-messages", "-z", &from];
        let words = words.into_iter().chain([ours.as_str(), theirs.as_str()]);
        let merge = self.git(Purpose::TheCommand, words);
        // Where the change does not fit, the tree holds the files with both sides in them.
        let (merged, has_fitted) = match self.made_tree(merge, &[NO], ends) {
            Err(Unanswered::Git { code, said }) => {
                // Git reads what the files held before only for some changes, so it is no fault until git fails.
                let before = self.plan_between(base, theirs, ends)?;
                self.refuse_missing_objects(name, &before.objects, ends)?;
                return Err(Unanswered::Git { code, said });
            }
            made => made?,
        };
        // Git would start another git to say that there is nothing to commit.
        if has_fitted && !request.has("--no-commit") {
            let ours_tree = match self.head_id(ends)? {
                Some(head) => self.commit_id(format!("{head}^{{tree}}").as_bytes(), ends)?,
                None => ours.clone(),
            };
            if merged == ours_tree {
                let start: &[u8] = b"the change of ";
                let end: &[u8] = b" is already there: nothing was changed";
                return Err([start, source.as_bytes(), end].concat().into());
            }
        }
        let planned = self.plan_between(&merged, &ours, ends)?;
        if is_revert && !request.has("--no-edit") {
            arguments.push(b"--no-edit".to_vec());
        }
        arguments.push(id.into_bytes());
        Ok(Step::on_files(arguments, planned, Some(merged)))
    }

    /// Returns what changes when the files become those of the commit.
    /// With `is_forced`, the changes that are in no commit go too.
    fn plan_change_to(
        &mut self,
        target: &str,
        is_forced: bool,
        ends: &Ends,
    ) -> Result<Planned, Unanswered> {
        let now = match self.head_id(ends)? {
            Some(now) => now,
            None => self.empty_tree(ends)?,
        };
        let mut planned = self.plan_between(target, &now, ends)?;
        if is_forced {
            planned.add(self.plan_overwriting(target, ends)?);
        }
        Ok(planned)
    }

    /// Runs a git that makes a tree and nothing that leads to it.
    /// It returns the name of the tree, and whether git ended with 0.
    fn made_tree(
        &mut self,
        mut run: super::rooms::Run,
        accepted: &[u8],
        ends: &Ends,
    ) -> Result<(String, bool), Unanswered> {
        run.most = MOST_ANSWERED;
        let done = self.run(&run, ends)?;
        if done.code != 0 && !accepted.contains(&done.code) {
            return Err(Unanswered::Git {
                code: done.code,
                said: done.errors.trim_ascii().to_vec(),
            });
        }
        let mut lines = done.output.split(|byte| matches!(byte, b'\0' | b'\n'));
        let id = lines.next().unwrap_or_default();
        Ok((String::from_utf8_lossy(id).into_owned(), done.code == 0))
    }

    /// Returns the name of the tree without files, which need not be in the repository.
    fn empty_tree(&mut self, ends: &Ends) -> Result<String, Unanswered> {
        let question = self.git(Purpose::Question, ["hash-object", "-t", "tree", "--stdin"]);
        let done = self.question(question, &[], ends)?;
        Ok(String::from_utf8_lossy(done.output.trim_ascii()).into_owned())
    }

    /// Returns the full name of the commit that is checked out, and nothing before the first one.
    pub(super) fn head_id(&mut self, ends: &Ends) -> Result<Option<String>, Unanswered> {
        let head = self.head(ends)?;
        Ok((!head.is_empty()).then(|| String::from_utf8_lossy(&head).into_owned()))
    }

    /// Returns the full name of the commit that the request names, or else of the one that is checked out.
    fn commit_or_head(
        &mut self,
        request: &Request,
        ends: &Ends,
    ) -> Result<Option<String>, Unanswered> {
        match &request.source {
            Some(source) => Ok(Some(self.commit_named(source.as_bytes(), ends)?)),
            None => self.head_id(ends),
        }
    }

    /// Returns the full name of the commit that the agent wrote a name of. A tag leads to its commit.
    fn commit_named(&mut self, written: &[u8], ends: &Ends) -> Result<String, Vec<u8>> {
        let written = if written == b"-" { b"@{-1}" } else { written };
        let id = self.commit_id(written, ends)?;
        let of_tag = format!("{id}^{{commit}}");
        let found = self.find_id(of_tag.as_bytes(), ends)?;
        found.ok_or_else(|| names_no_commit(written))
    }

    /// Returns the one parent of the commit, or the tree without files for a first commit.
    /// It refuses a merge, whose change depends on the parent that it is seen from.
    fn only_parent(&mut self, id: &str, ends: &Ends) -> Result<String, Unanswered> {
        let words = ["rev-list", "--parents", "--max-count=1", id];
        let question = self.git(Purpose::Question, words);
        let done = self.question(question, &[], ends)?;
        let line = String::from_utf8_lossy(&done.output).into_owned();
        let mut parents = line.split_ascii_whitespace().skip(1);
        match (parents.next(), parents.next()) {
            (None, _) => self.empty_tree(ends),
            (Some(parent), None) => Ok(parent.to_owned()),
            (Some(_), Some(_)) => Err(format!(
                "{id} is a merge, and the git door takes only a commit with one parent: \
                 have it done outside the tent"
            )
            .into_bytes()
            .into()),
        }
    }

    /// Reports whether the later commit has the other one in its history. A commit counts as in its own.
    fn is_ancestor(&mut self, one: &str, later: &str, ends: &Ends) -> Result<bool, Unanswered> {
        let words = ["merge-base", "--is-ancestor", one, later];
        let question = self.git(Purpose::Question, words);
        Ok(self.question(question, &[NO], ends)?.code == 0)
    }

    /// Returns what the agent wrote the name of, as git would find it: a branch, a commit, or a branch of a remote.
    fn target_of(&mut self, written: &[u8], ends: &Ends) -> Result<Target, Unanswered> {
        if let Some(branch) = self.branch_named(written, ends)? {
            return Ok(Target::Branch(branch));
        }
        let unnamed = match self.commit_named(written, ends) {
            Ok(id) => return Ok(Target::Commit(id)),
            Err(words) => words,
        };
        match self.remote_branch(written, ends)? {
            Some(id) => Ok(Target::OfRemote(id)),
            None => Err(unnamed.into()),
        }
    }

    /// Returns the short name of the branch that is written so, or that was checked out before.
    fn branch_named(&mut self, written: &[u8], ends: &Ends) -> Result<Option<Vec<u8>>, Unanswered> {
        let written = if written == b"-" { b"@{-1}" } else { written };
        let full = if written.starts_with(b"@{-") {
            let words = ["rev-parse", "--symbolic-full-name"].map(str::as_bytes);
            let question = self.git(Purpose::Question, words.into_iter().chain([written]));
            let done = self.question(question, &[NO, GIVEN_UP], ends)?;
            done.output.trim_ascii().to_vec()
        } else {
            [BRANCHES.as_bytes(), written].concat()
        };
        let Some(name) = full.strip_prefix(BRANCHES.as_bytes()) else {
            return Ok(None);
        };
        // Git would take such a name for an option.
        if name.starts_with(b"-") {
            return Ok(None);
        }
        let words = ["show-ref", "--verify", "--quiet", "--"].map(str::as_bytes);
        let question = self.git(
            Purpose::Question,
            words.into_iter().chain([full.as_slice()]),
        );
        let done = self.question(question, &[NO, GIVEN_UP], ends)?;
        Ok((done.code == 0).then(|| name.to_vec()))
    }

    /// Returns the commit of the branch with the short name when just one remote has it.
    fn remote_branch(&mut self, name: &[u8], ends: &Ends) -> Result<Option<String>, Unanswered> {
        if !self.is_good_name(BRANCHES, name, ends)? {
            return Ok(None);
        }
        let start = ["for-each-ref", "--format=%(objectname) %(refname)"].map(str::as_bytes);
        let pattern = [REMOTE_BRANCHES.as_bytes(), b"*/", name].concat();
        let question = self.git(
            Purpose::Question,
            start.into_iter().chain([pattern.as_slice()]),
        );
        let done = self.question(question, &[], ends)?;
        let mut ids = done
            .output
            .split(|&byte| byte == b'\n')
            .filter(|line| !line.is_empty())
            .filter_map(|line| line.split(|&byte| byte == b' ').next())
            .map(|id| String::from_utf8_lossy(id).into_owned());
        let first = ids.next();
        if ids.next().is_some() {
            let why = b" is a branch of more than one remote: name one, as in origin/";
            return Err([name, why, name].concat().into());
        }
        Ok(first)
    }

    /// Returns the full name of a branch or tag to make, and refuses a name that git has no room for.
    fn full_new_name(
        &mut self,
        prefix: &str,
        name: &[u8],
        ends: &Ends,
    ) -> Result<Vec<u8>, Unanswered> {
        if !self.is_good_name(prefix, name, ends)? {
            return Err([name, b" cannot be the name of a branch or tag"]
                .concat()
                .into());
        }
        Ok([prefix.as_bytes(), name].concat())
    }

    /// Reports whether a branch or tag can have the name, and git takes it for no option.
    fn is_good_name(&mut self, prefix: &str, name: &[u8], ends: &Ends) -> Result<bool, Unanswered> {
        if name.starts_with(b"-") || name == b"HEAD" {
            return Ok(false);
        }
        let full = [prefix.as_bytes(), name].concat();
        let words = [b"check-ref-format".as_slice(), &full];
        let question = self.git(Purpose::Question, words);
        Ok(self.question(question, &[NO], ends)?.code == 0)
    }
}

/// Returns the command and the options of the request, as they stand first on the command line of git.
fn start_of(taken: &Taken) -> Vec<Vec<u8>> {
    let options = taken.request().options.iter();
    [taken.command().name.as_bytes().to_vec()]
        .into_iter()
        .chain(options.map(|option| option.clone().into_bytes()))
        .collect()
}
