//! Pushes the branch that is checked out. A git in the room for questions packs the commits that the other end lacks,
//! and a git outside, in an empty repository of its own, sends them to the address that the user said yes to.
//!
//! The agent's repository gives the name of its branch, objects, and an address that must be the settled one.
//! Nothing that another program said goes to the agent, since it can hold a part of a login.

use std::collections::{BTreeMap, BTreeSet};
use std::ffi::OsStr;
use std::fs;
use std::os::unix::ffi::OsStrExt;

use super::far_git::{FarGit, not_written};
use super::history::BRANCHES;
use super::hooks::skipped_hooks;
use super::push_address::{Destination, read_push_address};
use super::request::Taken;
use super::rooms::{Done, Room, Run};
use super::settings::Purpose;
use super::your_settings::Reader;
use crate::camp::read_agreement;
use crate::doors::door::waiting::Ends;
use crate::doors::git_door::table::{PUSH_MAIN, REMOTE};
use crate::escape;
use crate::finished::PushAddress;
use crate::list::FullPath;

/// The branches that count as main ones whatever the other end says.
const MAIN_BRANCHES: [&[u8]; 2] = [b"main", b"master"];

/// The most bytes of commits and files that are sent at once.
const MOST_SENT: usize = 256 << 20;

/// The exit code of git for a question that is answered with no.
const NO: u8 = 1;

/// Matches the settings of a repository that decide how git reaches another machine, or what it sends there.
const REACHING_PATTERN: &str = concat!(
    r"^(credential\..*|http\..*|url\..*|ssh\..*|protocol\..*",
    r"|core\.(sshcommand|askpass|gitproxy)",
    r"|remote\.origin\.(proxy|proxyauthmethod|receivepack|vcs|mirror|push|serveroption))$"
);

/// What the other end said about its branches.
#[derive(Default)]
struct FarBranches {
    /// The full name of the branch that it names as its own, when it does.
    main: Option<Vec<u8>>,
    /// The branches that only stand for another.
    links: BTreeSet<Vec<u8>>,
    /// The commit of each branch, by the full name of the branch.
    ids: BTreeMap<Vec<u8>, String>,
}

impl FarBranches {
    /// Reads what `git ls-remote --symref` printed. What has another form is passed over.
    fn read(printed: &[u8]) -> Self {
        let mut far = Self::default();
        for line in printed.split(|&byte| byte == b'\n') {
            let Some(at) = line.iter().position(|&byte| byte == b'\t') else {
                continue;
            };
            let (value, name) = (&line[..at], &line[at + 1..]);
            if let Some(target) = value.strip_prefix(b"ref: ") {
                if name == b"HEAD" {
                    far.main = Some(target.to_vec());
                } else {
                    far.links.insert(name.to_vec());
                }
            } else if name.starts_with(BRANCHES.as_bytes())
                && !value.is_empty()
                && value.iter().all(u8::is_ascii_hexdigit)
            {
                let id = String::from_utf8_lossy(value).into_owned();
                far.ids.insert(name.to_vec(), id);
            }
        }
        far
    }
}

/// What a push sends.
struct Sent {
    pack: Vec<u8>,
    /// The commits in it whose parents are left out, since the other end has them.
    edges: Vec<String>,
    /// Whether an edge is no branch of the other end, which must then be asked whether it has it.
    has_unnamed_edge: bool,
}

impl Room {
    /// Pushes the branch that the request is for. The room for questions must be open and the settings read.
    /// The words of a refusal are not safe to print.
    pub(super) fn push(
        &mut self,
        yours: &Reader,
        taken: &Taken,
        ends: &Ends,
    ) -> Result<Done, Vec<u8>> {
        let request = taken.request();
        let branch = self.branch_to_push(taken, ends)?;
        let short = escape::text(&branch[BRANCHES.len()..]);
        if MAIN_BRANCHES.contains(&&branch[BRANCHES.len()..]) {
            self.refuse_main(&format!("{short} counts as a main branch"))?;
        }
        let to = self.settled_address(yours)?;
        let address = str::from_utf8(to.address.as_bytes())
            .map_err(|_| format!("the address of {REMOTE} is no text in UTF-8").into_bytes())?;
        let commit = [&branch, b"^{commit}".as_slice()].concat();
        let id = self.commit_id(&commit, ends)?;
        let hooked = self.hooked_events(taken.command(), request, ends)?;
        let unused = self.unused_reaching_settings(ends)?;
        let left_out = (!unused.is_empty()).then(|| {
            let names = unused.join(&b", "[..]);
            let start: &[u8] = b"these settings of the repository were not used: ";
            [start, &names].concat()
        });
        // A push that fails may fail just for the want of one of them.
        let with_left_out = |words: Vec<u8>| match &left_out {
            Some(left_out) => [words.as_slice(), b"; ", left_out].concat(),
            None => words,
        };

        let folder = self.maker.new_folder()?;
        let camp_folder = self.maker.camp_folder();
        let place = self.folder.as_path();
        let far = FarGit::open(yours, place, camp_folder, folder, id.len(), &to, ends)?;
        let branches = self
            .far_branches(&far, address, ends)
            .map_err(&with_left_out)?;
        match &branches.main {
            Some(main) if *main == branch => {
                self.refuse_main(&format!("{short} is the main branch of {REMOTE}"))?;
            }
            None => self.refuse_main(&format!("{REMOTE} does not say which its main branch is"))?,
            Some(_) => {}
        }
        if branches.links.contains(&branch) {
            return Err(format!("{short} only stands for another branch on {REMOTE}").into_bytes());
        }

        let mut done = Done::default();
        let mut say = |words: String| {
            done.errors
                .extend(format!("tenter: {words}\n").into_bytes())
        };
        if branches.ids.get(&branch) == Some(&id) {
            say(format!(
                "{short} on {REMOTE} is at {id} already, so nothing was sent"
            ));
        } else {
            let known = self.known_far_commits(&branches, &branch, &id, ends)?;
            let sent = self.pack_for(&id, &known, ends)?;
            self.send(&far, sent, address, &id, &branch, ends)
                .map_err(&with_left_out)?;
            say(format!("{short} is pushed to {REMOTE}, at {id}"));
        }
        if request.has("--set-upstream") {
            say("the tracked branch was not set, since that changes the settings of the repository: \
                 git push does the same without it"
                .to_owned());
        }
        if let Some(left_out) = &left_out {
            say(escape::text(left_out));
        }
        // The push is done, so a question without an answer changes nothing of it.
        if let Ok(now) = self.find_id(&commit, ends)
            && now.as_ref() != Some(&id)
        {
            say(format!(
                "{short} was moved meanwhile, and what came after {id} was not sent"
            ));
        }
        done.errors
            .extend(skipped_hooks(hooked, request, done.code, false));
        Ok(done)
    }

    /// Returns the full name of the branch that is checked out, and refuses a request for any other.
    fn branch_to_push(&mut self, taken: &Taken, ends: &Ends) -> Result<Vec<u8>, Vec<u8>> {
        let question = self.git(Purpose::Question, ["symbolic-ref", "--quiet", "HEAD"]);
        let done = self.ask(question, &[NO], ends)?;
        let name = done.output.trim_ascii();
        let Some(short) = name.strip_prefix(BRANCHES.as_bytes()) else {
            return Err(
                b"no branch is checked out, and the git door pushes only that one".to_vec(),
            );
        };
        let asked = taken.request().source.as_ref();
        if let Some(asked) = asked.filter(|asked| asked.as_bytes() != short) {
            let words: [&[u8]; 4] = [
                asked.as_bytes(),
                b" is not the branch that is checked out, which is ",
                short,
                b": the git door pushes only that one, to the same name",
            ];
            return Err(words.concat());
        }
        let question = self.git(Purpose::Question, ["rev-parse", "--is-shallow-repository"]);
        if self.ask(question, &[], ends)?.output.trim_ascii() == b"true" {
            return Err(
                b"the repository holds only a part of its history, and the git door pushes from none such: \
                  someone outside can fetch the rest with git fetch --unshallow"
                    .to_vec(),
            );
        }
        Ok(name.to_vec())
    }

    /// Refuses a push to a branch that is or may be a main one, for the reason given,
    /// unless the policy opens for that. The reason must be safe to print.
    fn refuse_main(&self, reason: &str) -> Result<(), Vec<u8>> {
        let mut words = self.list.git_commands.iter();
        if words.any(|word| word.as_bytes() == PUSH_MAIN.as_bytes()) {
            return Ok(());
        }
        Err(format!(
            "{reason}, and this tent does not push to one: push a branch of another name, \
             or have someone outside add {PUSH_MAIN} to the line git of the policy and start a new tent"
        )
        .into_bytes())
    }

    /// Returns the address of the repository, and refuses one that the user has not said yes to.
    fn settled_address(&self, yours: &Reader) -> Result<Destination, Vec<u8>> {
        let destination = read_push_address(yours.git, &self.checkout, yours.limit)?;
        let destination = destination.ok_or_else(|| {
            format!("the repository has no address for {REMOTE}: someone outside must add it")
        })?;
        let common = self.checkout.common_folder.as_os_str().as_bytes();
        let wanted = PushAddress {
            repository: FullPath::new(common.to_vec())
                .expect("the path of a checkout is looked up"),
            address: destination.address.clone(),
        };
        let settled = read_agreement(self.maker.camp_folder()).map_err(|failure| failure.text())?;
        if !settled.pushes.contains(&wanted) {
            return Err(format!(
                "the user has not said yes to the address that {REMOTE} has in this repository now: \
                 someone outside must run tenter up, which shows it and asks"
            )
            .into_bytes());
        }
        Ok(destination)
    }

    /// Returns the names of the repository's own settings that git would have reached the other end by, each once.
    /// They are not safe to print.
    fn unused_reaching_settings(&mut self, ends: &Ends) -> Result<Vec<Vec<u8>>, Vec<u8>> {
        let words = ["config", "--null", "--show-scope", "--name-only"];
        let words = words.into_iter().chain(["--get-regexp", REACHING_PATTERN]);
        let question = self.git(Purpose::Question, words);
        let done = self.ask(question, &[NO], ends)?;
        let parts: Vec<&[u8]> = done.output.split(|&byte| byte == 0).collect();
        let names: BTreeSet<&[u8]> = parts
            .as_chunks::<2>()
            .0
            .iter()
            // The settings that the doorman itself gives git have this scope.
            .filter(|[scope, _]| *scope != b"command")
            .map(|[_, name]| *name)
            .collect();
        Ok(names.into_iter().map(<[u8]>::to_vec).collect())
    }

    /// Asks the other end for its branches.
    fn far_branches(
        &self,
        far: &FarGit,
        address: &str,
        ends: &Ends,
    ) -> Result<FarBranches, Vec<u8>> {
        let words = [
            "ls-remote",
            "--symref",
            "--",
            address,
            "HEAD",
            "refs/heads/*",
        ];
        let done = far.run(&words, ends)?;
        if done.code != 0 {
            return Err(self.why_failed(&done.errors));
        }
        if done.is_cut {
            return Err(format!("{REMOTE} has more branches than the git door reads").into_bytes());
        }
        Ok(FarBranches::read(&done.output))
    }

    /// Returns the commits that both ends have, as far as this one can tell from the branches of the other.
    /// It refuses when the branch there has commits that the one here lacks, since only force would push then.
    fn known_far_commits(
        &mut self,
        far: &FarBranches,
        branch: &[u8],
        id: &str,
        ends: &Ends,
    ) -> Result<BTreeSet<String>, Vec<u8>> {
        let old = far.ids.get(branch);
        let asked: BTreeSet<&String> = match old {
            Some(old) => [old].into(),
            None => far.ids.values().collect(),
        };
        let mut question = self.plain_question(["cat-file", "--batch-check"]);
        question.input = asked
            .iter()
            .map(|id| format!("{id}\n"))
            .collect::<String>()
            .into();
        let done = self.ask(question, &[], ends)?;
        let lines = String::from_utf8_lossy(&done.output).into_owned();
        let known: BTreeSet<String> = lines
            .lines()
            .filter_map(|line| {
                let mut words = line.split(' ');
                let id = words.next()?;
                (words.next() == Some("commit")).then(|| id.to_owned())
            })
            .collect();
        if let Some(old) = old {
            let is_later = known.contains(old) && {
                let question = self.plain_question(["merge-base", "--is-ancestor", old, id]);
                self.ask(question, &[NO], ends)?.code == 0
            };
            if !is_later {
                return Err(self.behind());
            }
        }
        Ok(known)
    }

    /// Returns the words for a branch that has commits on the other end which the one here lacks.
    fn behind(&self) -> Vec<u8> {
        format!(
            "the branch on {REMOTE} has commits that the one here lacks, and the git door never pushes with force: \
             have someone fetch them outside the tent, and make the commits on top of them"
        )
        .into_bytes()
    }

    /// Packs the commit with all that the other end needs for it, when that has the known commits.
    fn pack_for(
        &mut self,
        id: &str,
        known: &BTreeSet<String>,
        ends: &Ends,
    ) -> Result<Sent, Vec<u8>> {
        let excluded: String = known.iter().map(|id| format!("^{id}\n")).collect();
        let range = format!("{id}\n{excluded}");
        let commits = self.listed(&["--boundary"], &range, ends)?;
        let (edges, commits): (Vec<&str>, Vec<&str>) =
            commits.lines().partition(|line| line.starts_with('-'));
        let mut edges: Vec<String> = edges.iter().map(|edge| edge[1..].to_owned()).collect();
        let mut objects = self.listed(&["--objects", "--no-object-names"], &range, ends)?;
        if commits.is_empty() {
            edges = vec![id.to_owned()];
        }
        // Git there leaves out what lies in a commit that is named as known, and reads the whole of any other.
        let (named, unnamed): (Vec<&String>, Vec<&String>) =
            edges.iter().partition(|edge| known.contains(*edge));
        let has_unnamed_edge = !unnamed.is_empty();
        for (edges, filter) in [(named, "--filter=blob:none"), (unnamed, "--no-filter")] {
            if edges.is_empty() {
                continue;
            }
            let input: String = edges.iter().map(|edge| format!("{edge}\n")).collect();
            let options = ["--objects", "--no-object-names", "--no-walk", filter];
            objects.push_str(&self.listed(&options, &input, ends)?);
        }
        let mut packing = self.plain_question(["pack-objects", "--stdout", "-q"]);
        packing.input = objects.into_bytes();
        packing.most = MOST_SENT;
        let packed = self.run(&packing, ends)?;
        if packed.is_cut {
            let advice = if has_unnamed_edge {
                format!(
                    "the files of the commit that the branch forks from count too, since no branch of {REMOTE} \
                     that is known here ends there: have someone push the branch outside the tent"
                )
            } else {
                format!(
                    "have someone push the branch outside the tent, or fetch there first when {REMOTE} has most of it"
                )
            };
            return Err(format!(
                "there is more to send than the {} MiB that the git door takes at once: {advice}",
                MOST_SENT >> 20
            )
            .into_bytes());
        }
        if packed.code != 0 {
            let start: &[u8] = b"git could not pack the commits: ";
            return Err([start, packed.errors.trim_ascii()].concat());
        }
        Ok(Sent {
            pack: packed.output,
            edges,
            has_unnamed_edge,
        })
    }

    /// Returns what `git rev-list` prints with the options for the commits on its input.
    fn listed(&mut self, options: &[&str], input: &str, ends: &Ends) -> Result<String, Vec<u8>> {
        let words = ["rev-list"].into_iter().chain(options.iter().copied());
        let mut question = self.plain_question(words.chain(["--stdin"]));
        question.input = input.into();
        let done = self.ask(question, &[], ends)?;
        Ok(String::from_utf8_lossy(&done.output).into_owned())
    }

    /// Returns a git that asks something, and reads every commit as it is:
    /// not another that the repository puts in its place, and with its own parents.
    fn plain_question<A: Into<Vec<u8>>>(&self, arguments: impl IntoIterator<Item = A>) -> Run {
        let mut question = self.git(Purpose::Question, arguments);
        for (name, value) in [
            ("GIT_NO_REPLACE_OBJECTS", "1"),
            ("GIT_GRAFT_FILE", "/dev/null"),
        ] {
            question.environment.push((name.into(), value.into()));
        }
        question
    }

    /// Sends the commit to the branch at the address, without force.
    fn send(
        &self,
        far: &FarGit,
        sent: Sent,
        address: &str,
        id: &str,
        branch: &[u8],
        ends: &Ends,
    ) -> Result<(), Vec<u8>> {
        let pack = far.folder().join("objects/pack/pack-sent.pack");
        fs::write(&pack, &sent.pack).map_err(|error| not_written(&pack, error))?;
        // The other end can be slow, and the commits are not held in memory meanwhile.
        drop(sent.pack);
        if !sent.edges.is_empty() {
            let shallow = far.folder().join("shallow");
            fs::write(&shallow, sent.edges.join("\n") + "\n")
                .map_err(|error| not_written(&shallow, error))?;
        }
        let words = ["index-pack".as_ref(), pack.as_os_str()];
        let indexed = far.run(&words, ends)?;
        if indexed.code != 0 {
            let start: &[u8] = b"git could not read the packed commits: ";
            return Err([start, indexed.errors.trim_ascii()].concat());
        }
        let what = [id.as_bytes(), b":", branch].concat();
        let negotiate = format!("push.negotiate={}", sent.has_unnamed_edge);
        let options = ["--porcelain", "--no-verify", "--no-thin"];
        let words = ["-c", &negotiate, "push"].into_iter().chain(options);
        let words = words.chain(["--", address]).map(OsStr::new);
        let words: Vec<&OsStr> = words.chain([OsStr::from_bytes(&what)]).collect();
        let done = far.run(&words, ends)?;
        if done.code == 0 {
            return Ok(());
        }
        let mut lines = done.output.split(|&byte| byte == b'\n');
        let refused = lines.find(|line| line.starts_with(b"!\t"));
        let has = |words: &str| {
            refused.is_some_and(|line| {
                line.windows(words.len())
                    .any(|part| part == words.as_bytes())
            })
        };
        if has("[rejected]") {
            return Err(self.behind());
        }
        if has("[remote rejected]") {
            return Err(self.unheard(
                "the other end refused the branch, as it does for a protected one or by a rule of its own",
            ));
        }
        Err(self.why_failed(&done.errors))
    }

    /// Returns the words for a git that could not reach the other end, by what it said. They hold nothing of that.
    fn why_failed(&self, said: &[u8]) -> Vec<u8> {
        const KNOWN: [(&[&str], &str); 3] = [
            (
                &["host key verification failed"],
                "ssh does not know the other end yet: someone outside must connect to it once",
            ),
            (
                &[
                    "could not resolve",
                    "failed to connect",
                    "could not connect",
                    "couldn't connect",
                    "connection refused",
                    "connection timed out",
                    "network is unreachable",
                ],
                "the other end cannot be reached",
            ),
            (
                &[
                    "could not read username",
                    "could not read password",
                    "authentication failed",
                    "permission denied",
                    "returned error: 401",
                    "returned error: 403",
                ],
                "no login was found that the other end takes, and the git door asks nobody for a password",
            ),
        ];
        let said = String::from_utf8_lossy(said).to_ascii_lowercase();
        let known = KNOWN
            .iter()
            .find(|(signs, _)| signs.iter().any(|sign| said.contains(sign)));
        self.unheard(known.map_or("git could not push", |(_, why)| *why))
    }

    /// Returns the reason, with where someone outside sees what was said. The reason must be safe to print.
    fn unheard(&self, reason: &str) -> Vec<u8> {
        let start = format!(
            "{reason}. What was said is not shown here, since it can hold a login: \
             someone outside sees it with git push in "
        );
        [start.as_bytes(), self.top()].concat()
    }
}
