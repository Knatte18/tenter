//! Starts `git` in real tents where the git folder is locked, and looks at what git, the shim or a stand-in for the
//! git doorman gets to do.

mod lists;
mod tents;

use std::env;
use std::fs::{self, File};
use std::io::{self, Write};
use std::os::fd::AsFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixListener;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::mpsc::{self, Receiver, Sender};
use std::thread;

use serde_json::{Value, json};
use tenter::doors::door::calling::Call;
use tenter::doors::door::doorway::serve::{CallEnd, Doorman, Ended, Streams, Work, take_calls};

use lists::{link, raw};
use tents::{PART, Project, USUAL_LIMITS, own_program, run_test_in_tent};

/// The file that the name `git` leads to on the machine.
fn git_file() -> PathBuf {
    fs::canonicalize("/usr/bin/git").expect("the machine has git")
}

/// Returns what git writes when it runs in the project outside any tent, with none of the settings of the machine.
fn git_outside(project: &Project, arguments: &[&str]) -> String {
    let ended = Command::new(git_file())
        .args(["-c", "user.name=a", "-c", "user.email=a@example.com"])
        .args(arguments)
        .current_dir(&project.folder)
        .env_clear()
        .env("GIT_CONFIG_GLOBAL", "/dev/null")
        .env("GIT_CONFIG_NOSYSTEM", "1")
        .output()
        .unwrap();
    assert!(ended.status.success(), "{ended:?}");
    String::from_utf8(ended.stdout).unwrap()
}

/// Returns a project that is a repository with one commit and a change after it.
fn repository(name: &str) -> Project {
    let project = Project::new(name);
    git_outside(&project, &["init", "--quiet"]);
    fs::write(project.folder.join("file"), "before").unwrap();
    git_outside(&project, &["add", "file"]);
    git_outside(&project, &["commit", "--quiet", "--message", "first"]);
    fs::write(project.folder.join("file"), "after").unwrap();
    project
}

/// Returns the list of a tent with git, where the project can be changed but not its git folder.
fn list_with_git(project: &Project, script: &str) -> Value {
    let mut list = project.list(script);
    list["finished"]["places"] = project.places(&[&project.folder.join(".git"), &own_program()]);
    list["git"] = raw(git_file().as_os_str().as_bytes());
    list
}

#[test]
fn git_in_a_tent_answers_as_git_or_says_what_to_do_instead() {
    let project = repository("git");
    let status = git_outside(&project, &["status"]);
    let log = git_outside(&project, &["log"]);
    // Each has its exit code, its output, and a part of the line that tenter adds, which is empty when it adds none.
    let cases = [
        ("git status", 0, &*status, ""),
        ("git log", 0, &*log, ""),
        ("git config --get a.b", 1, "", ""),
        ("git -C . branch new", 128, "", "git show HEAD:<file>"),
        ("git rm -qf file", 128, "", "rm or mv in place of git rm"),
        (
            "git mv file other",
            128,
            "",
            "with the pack git and the line git: [add, commit, mv] in the policy",
        ),
        (
            "git -c alias.ci=commit ci -qam x",
            128,
            "",
            "write add or commit out",
        ),
        ("git --git-dir .git branch new", 128, "", ""),
        ("git commit --amend", 128, "", "make a new commit"),
        ("git -c a.b=c add file", 128, "", "leave -c out"),
        (
            "GIT_LITERAL_PATHSPECS=1 git add file",
            128,
            "",
            "env -u GIT_LITERAL_PATHSPECS",
        ),
        (
            "git commit -m x",
            128,
            "",
            "try again in a few seconds, and when that does not help, someone outside the tent must run tenter up",
        ),
        ("git -c alias.end='!kill -TERM $PPID' end", 143, "", ""),
        (
            "git init -q /tmp/new && cd /tmp/new && git config user.name a && git config user.email a@example.com && \
             git commit -q --allow-empty -m made && git log --format=%s",
            0,
            "made\n",
            "",
        ),
    ];
    for (script, code, output, said) in cases {
        let list = list_with_git(&project, script);
        let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
        assert_eq!(ended.status.code(), Some(code), "{script}: {ended:?}");
        assert_eq!(String::from_utf8_lossy(&ended.stdout), output, "{script}");
        let errors = String::from_utf8_lossy(&ended.stderr);
        let line = errors.lines().find(|line| line.starts_with("tenter: "));
        assert_eq!(line.is_some(), !said.is_empty(), "{script}: {errors}");
        assert!(
            line.unwrap_or_default().contains(said),
            "{script}: {errors}"
        );
    }
}

/// What each git in the tent of the stand-in reads.
const INPUT: &str = "a\0b\nc";

/// A command line that is sent: its words, split at the spaces, and the command, the options, the message or the
/// commit that files come from, and the paths of the request.
type Sent = (
    &'static str,
    &'static str,
    &'static [&'static str],
    Option<&'static str>,
    &'static [&'static str],
);

/// The command lines that the shim takes, and what is sent of them.
const SENT: &[Sent] = &[
    (
        "add -fv a --chmod=+x -- -b",
        "add",
        &["--force", "--verbose", "--chmod=+x"],
        None,
        &["a", "-b"],
    ),
    (
        "stage --all --chmod -x -n",
        "add",
        &["--all", "--chmod=-x", "--dry-run"],
        None,
        &[],
    ),
    (
        "add -AuN --force --verbose",
        "add",
        &[
            "--all",
            "--update",
            "--intent-to-add",
            "--force",
            "--verbose",
        ],
        None,
        &[],
    ),
    (
        "add --update --intent-to-add --dry-run",
        "add",
        &["--update", "--intent-to-add", "--dry-run"],
        None,
        &[],
    ),
    (
        "commit --all --quiet --signoff --no-verify --no-gpg-sign --dry-run --file x",
        "commit",
        &[
            "--all",
            "--quiet",
            "--signoff",
            "--no-verify",
            "--no-gpg-sign",
            "--dry-run",
        ],
        Some("from x\n"),
        &[],
    ),
    (
        "commit --include --only",
        "commit",
        &["--include", "--only"],
        None,
        &[],
    ),
    (
        "add --pathspec-from-file=- --pathspec-file-nul",
        "add",
        &[],
        None,
        &["a", "b\nc"],
    ),
    (
        "commit -qm first -msecond --message=a=b --message fourth -s",
        "commit",
        &["--quiet", "--signoff"],
        Some("first\n\nsecond\n\na=b\n\nfourth"),
        &[],
    ),
    (
        "commit -nF - --allow-empty",
        "commit",
        &["--no-verify", "--allow-empty"],
        Some(INPUT),
        &[],
    ),
    ("commit -am text", "commit", &["--all"], Some("text"), &[]),
    (
        "commit -im x a -- -b",
        "commit",
        &["--include"],
        Some("x"),
        &["a", "-b"],
    ),
    (
        "commit -o -mx --pathspec-from-file list",
        "commit",
        &["--only"],
        Some("x"),
        &["plain", "tab\tand \"\u{e9}\""],
    ),
    ("rm -rq a", "rm", &["-r", "--quiet"], None, &["a"]),
    (
        "rm -fn --cached -- --cached",
        "rm",
        &["--force", "--dry-run", "--cached"],
        None,
        &["--cached"],
    ),
    (
        "mv -fkv a b",
        "mv",
        &["--force", "-k", "--verbose"],
        None,
        &["a", "b"],
    ),
    (
        "restore -SWs HEAD a",
        "restore",
        &["--staged", "--worktree"],
        Some("HEAD"),
        &["a"],
    ),
    (
        "restore -q --source=HEAD --pathspec-from-file list",
        "restore",
        &["--quiet"],
        Some("HEAD"),
        &["plain", "tab\tand \"\u{e9}\""],
    ),
    (
        "reset -q HEAD file",
        "reset",
        &["--quiet"],
        Some("HEAD"),
        &["file"],
    ),
    ("reset file gone", "reset", &[], None, &["file", "gone"]),
    ("reset -- HEAD", "reset", &[], None, &["HEAD"]),
    ("checkout -- file", "checkout", &[], None, &["file"]),
    (
        "checkout HEAD -- file",
        "checkout",
        &[],
        Some("HEAD"),
        &["file"],
    ),
];

/// The command lines that the shim refuses, each with a part of the reason.
const REFUSED: &[(&str, &str)] = &[
    ("add --upd", "--upd"),
    ("add -vp", "add whole files"),
    ("add --chmod=+w a", "+x or -x"),
    ("add --all=x", "no value"),
    ("add --pathspec-from-file=x a", "together"),
    ("add --pathspec-file-nul", "--pathspec-from-file"),
    ("commit --mess x", "--mess"),
    ("commit --amend", "make a new commit"),
    ("commit --author=x -m x", "leave it out"),
    ("commit -m x -F y", "together"),
    ("commit -m", "needs a value"),
    ("rm -rx a", "-r, -f, --force"),
    ("restore -p file", "take whole files"),
    ("checkout -p", "take whole files"),
    ("checkout main", "the -- before the paths is missing"),
    ("checkout -b new", "git checkout [-q] [<commit>] -- <paths>"),
    ("checkout HEAD --", "the paths are missing"),
    ("reset --hard", "git reset [-q] [<commit>] [--] <paths>"),
    ("reset HEAD", "the paths are missing"),
    ("reset HEAD main -- file", "only one commit"),
];

/// A command line about branches or commits that is sent: its words, split at the spaces, and the command,
/// the options, the commit or branch, the new name, the message and the paths of the request.
type SentOnHistory = (
    &'static str,
    &'static str,
    &'static [&'static str],
    Option<&'static str>,
    Option<&'static str>,
    Option<&'static str>,
    &'static [&'static str],
);

/// The command lines that the shim takes in a tent with every command of the door, and what is sent of them.
const SENT_ON_HISTORY: &[SentOnHistory] = &[
    (
        "reset --hard HEAD",
        "reset",
        &["--hard"],
        Some("HEAD"),
        None,
        None,
        &[],
    ),
    ("reset HEAD", "reset", &[], Some("HEAD"), None, None, &[]),
    ("reset file", "reset", &[], None, None, None, &["file"]),
    (
        "reset -q HEAD file",
        "reset",
        &["--quiet"],
        Some("HEAD"),
        None,
        None,
        &["file"],
    ),
    (
        "checkout topic",
        "checkout",
        &[],
        Some("topic"),
        None,
        None,
        &[],
    ),
    (
        "checkout -fb new HEAD",
        "checkout",
        &["--force"],
        Some("HEAD"),
        Some("new"),
        None,
        &[],
    ),
    (
        "checkout HEAD -- file",
        "checkout",
        &[],
        Some("HEAD"),
        None,
        None,
        &["file"],
    ),
    (
        "switch --no-track -c new",
        "switch",
        &["--no-track"],
        None,
        Some("new"),
        None,
        &[],
    ),
    ("switch -", "switch", &[], Some("-"), None, None, &[]),
    (
        "branch new HEAD",
        "branch",
        &[],
        Some("HEAD"),
        Some("new"),
        None,
        &[],
    ),
    (
        "tag -am text v1",
        "tag",
        &["--annotate"],
        None,
        Some("v1"),
        Some("text"),
        &[],
    ),
    (
        "revert --no-edit HEAD",
        "revert",
        &["--no-edit"],
        Some("HEAD"),
        None,
        None,
        &[],
    ),
    (
        "cherry-pick -xn HEAD",
        "cherry-pick",
        &["-x", "--no-commit"],
        Some("HEAD"),
        None,
        None,
        &[],
    ),
    (
        "clean -fq -- file",
        "clean",
        &["--force", "--quiet"],
        None,
        None,
        None,
        &["file"],
    ),
    (
        "merge --ff-only topic",
        "merge",
        &["--ff-only"],
        Some("topic"),
        None,
        None,
        &[],
    ),
    ("push", "push", &[], None, None, None, &[]),
    (
        "push -u origin topic",
        "push",
        &["--set-upstream"],
        Some("topic"),
        None,
        None,
        &[],
    ),
];

/// The command lines that the shim refuses in such a tent, each with a part of the reason.
const REFUSED_ON_HISTORY: &[(&str, &str)] = &[
    (
        "reset --hard -- file",
        "git reset [-q] [<commit>] [--] <paths>",
    ),
    ("reset gone", "neither a commit nor a file"),
    ("checkout file", "only after a --"),
    ("checkout -B new", "a new name"),
    ("switch --ignore-other-worktrees x", "a branch of your own"),
    ("branch -D topic", "outside the tent"),
    ("branch -u x", "settings of the repository"),
    ("tag -s v1", "never signs"),
    ("cherry-pick --continue", "git commit -m"),
    ("cherry-pick a b", "only one commit"),
    ("cherry-pick -m 1 HEAD", "only a commit with one parent"),
    ("revert --mainline=1 HEAD", "only a commit with one parent"),
    ("clean -fd", "name the folder"),
    ("merge --no-ff topic", "more than --ff-only"),
    ("merge --continue", "git commit -m"),
    ("merge --abort", "git reset --hard"),
    ("push --force", "never pushes with force"),
    ("push --delete origin topic", "outside the tent"),
    ("push --tags", "only the branch that is checked out"),
    ("push origin", "takes only git push"),
    ("push -u", "takes only git push"),
    ("push https://example.com/a topic", "takes only git push"),
    ("push origin topic v1", "takes only git push"),
];

/// The command lines that the shim refuses in a tent that has only merge, each with a part of the reason.
const REFUSED_WITH_MERGE_ALONE: &[(&str, &str)] = &[
    ("merge --abort", "have it done outside the tent"),
    ("merge --continue", "git commit -m"),
];

/// The variables that a command line is started with, and what the shim says of them. It ends the line that it writes.
type Unused = (&'static str, &'static [&'static str], &'static str);

/// The command lines with variables that the door does not use.
const WITH_UNUSED_VARIABLES: &[Unused] = &[
    (
        "commit -m x",
        &["GIT_AUTHOR_NAME"],
        "GIT_AUTHOR_NAME: a commit has the name in the git settings outside the tent\n",
    ),
    (
        "commit -m x",
        &["GIT_AUTHOR_DATE"],
        "GIT_AUTHOR_DATE: a commit has the time when it is made\n",
    ),
    (
        "tag -am x v1",
        &["GIT_COMMITTER_DATE", "GIT_COMMITTER_NAME"],
        "GIT_COMMITTER_NAME, GIT_COMMITTER_DATE: a tag has the name in the git settings outside the tent \
         and the time when it is made\n",
    ),
];

/// The command lines of the door that only list something, which the real git answers in the tent.
const LISTING: &[&str] = &[
    "branch",
    "branch --merged",
    "branch -a",
    "tag -l",
    "tag -n1",
];

/// Gives the request of each call to the sender, and does nothing but answer it.
struct StandIn(Sender<Value>);

impl Doorman for StandIn {
    fn judge(&self, call: &Call) -> Result<Work, String> {
        let [request] = call.words.as_slice() else {
            return Err("a call has one request".to_owned());
        };
        let request = serde_json::from_slice(request.as_bytes()).unwrap();
        self.0.send(request).unwrap();
        Ok(Work::Code(Box::new(|streams: Streams, _: CallEnd| {
            let (mut output, mut errors) = (streams.output, streams.errors);
            output.write_all(b"out\xff").unwrap();
            errors.write_all(b"err").unwrap();
            7
        })))
    }
}

/// Answers every call at the socket in the tent, once it has given its request to the receiver that is returned.
fn stand_in_for_the_doorman() -> Receiver<Value> {
    fs::create_dir("/tmp/sockets").unwrap();
    let listener = UnixListener::bind("/tmp/sockets/door").unwrap();
    listener.set_nonblocking(true).unwrap();
    let (sender, requests) = mpsc::channel();
    thread::spawn(move || {
        let (never, _held) = io::pipe().unwrap();
        let ended = Ended {
            tent: never.as_fd(),
            door: never.as_fd(),
        };
        let faults = |words: &str| panic!("{words}");
        take_calls(listener, ended, &StandIn(sender), 1, &faults);
    });
    requests
}

/// Starts git with each command line in a tent, beside a stand-in for the doorman, and checks what that gets.
fn check_what_the_doorman_gets() {
    let requests = stand_in_for_the_doorman();
    let run = |line: &str| {
        let ended = Command::new("git")
            .args(line.split(' '))
            .stdin(File::open("input").unwrap())
            .output()
            .unwrap();
        (ended, requests.try_iter().collect::<Vec<Value>>())
    };
    let folder = env::current_dir().unwrap();
    let request = |folder: &Path, (_, command, options, text, paths): &Sent| {
        let (message, source) = match *command {
            "commit" => (*text, None),
            _ => (None, *text),
        };
        json!({
            "version": 1,
            "folder": raw(folder.as_os_str().as_bytes()),
            "command": command,
            "options": options,
            "message": message.map(raw),
            "source": source.map(raw),
            "new_name": null,
            "paths": paths.iter().map(raw).collect::<Vec<Value>>(),
        })
    };
    let check_refused = |refused: &[(&str, &str)]| {
        for (line, reason) in refused {
            let (ended, got) = run(line);
            assert_eq!(got, [] as [Value; 0], "{line}");
            assert_eq!(ended.status.code(), Some(128), "{line}: {ended:?}");
            let said = String::from_utf8(ended.stderr).unwrap();
            assert!(said.starts_with("tenter: error: "), "{line}: {said}");
            assert!(said.contains(reason), "{line}: {said}");
        }
    };
    let words = fs::read_to_string("/run/tenter/git-commands").unwrap();
    if words == "merge\n" {
        return check_refused(REFUSED_WITH_MERGE_ALONE);
    }
    if words.lines().any(|word| word == "switch") {
        for (line, command, options, source, new_name, message, paths) in SENT_ON_HISTORY {
            let (ended, got) = run(line);
            let want = json!({
                "version": 1,
                "folder": raw(folder.as_os_str().as_bytes()),
                "command": command,
                "options": options,
                "message": message.map(raw),
                "source": source.map(raw),
                "new_name": new_name.map(raw),
                "paths": paths.iter().map(raw).collect::<Vec<Value>>(),
            });
            assert_eq!(got, [want], "{line}: {ended:?}");
        }
        check_refused(REFUSED_ON_HISTORY);
        for (line, variables, said) in WITH_UNUSED_VARIABLES {
            let ended = Command::new("git")
                .args(line.split(' '))
                .envs(variables.iter().map(|variable| (variable, "x")))
                .output()
                .unwrap();
            assert_eq!(requests.try_iter().count(), 1, "{line}");
            let errors = String::from_utf8_lossy(&ended.stderr);
            assert!(errors.contains(said), "{line}: {errors}");
        }
        for line in LISTING {
            let (ended, got) = run(line);
            assert_eq!(got, [] as [Value; 0], "{line}");
            assert!(ended.status.success(), "{line}: {ended:?}");
        }
        return;
    }
    for sent in SENT {
        let (ended, got) = run(sent.0);
        assert_eq!(got, [request(&folder, sent)], "{}: {ended:?}", sent.0);
        let answer = (ended.status.code(), &*ended.stdout, &*ended.stderr);
        assert_eq!(
            answer,
            (Some(7), &b"out\xff"[..], &b"err"[..]),
            "{}",
            sent.0
        );
    }
    let elsewhere: Sent = (
        "-C inner --no-pager -c commit.gpgSign=false add a",
        "add",
        &[],
        None,
        &["a"],
    );
    let (ended, got) = run(elsewhere.0);
    let want = request(&folder.join("inner"), &elsewhere);
    assert_eq!(got, [want], "{ended:?}");
    check_refused(REFUSED);
}

#[test]
fn the_commands_of_the_door_reach_the_doorman_as_requests() {
    if env::var_os(PART).is_some() {
        return check_what_the_doorman_gets();
    }
    let project = repository("doorman");
    fs::create_dir(project.folder.join("inner")).unwrap();
    for (name, content) in [
        ("input", INPUT),
        ("x", "from x\n"),
        ("list", "plain\r\n\"tab\\tand \\\"\\303\\251\\\"\"\n"),
    ] {
        fs::write(project.folder.join(name), content).unwrap();
    }
    let on_files = ["add", "commit", "rm", "mv", "restore"].as_slice();
    let on_history = [
        "reset",
        "checkout",
        "switch",
        "branch",
        "commit",
        "tag",
        "revert",
        "cherry-pick",
        "clean",
        "merge",
        "push",
    ];
    for words in [on_files, &on_history, &["merge"]] {
        let mut list = list_with_git(&project, "");
        list["finished"]["git_commands"] = words.iter().map(raw).collect();
        run_test_in_tent(
            &mut list,
            "the_commands_of_the_door_reach_the_doorman_as_requests",
            "start git",
        );
        // The lock on sockets lets a program in the tent use only a socket that was made there.
        let places = list["finished"]["places"].as_array_mut().unwrap();
        places.push(link("/run/tenter/sockets", "/tmp/sockets"));
        let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
        assert!(ended.status.success(), "{words:?}: {ended:?}");
        let said = String::from_utf8_lossy(&ended.stdout);
        // A name that fits no test would also end well.
        assert!(said.contains("1 passed"), "{said}");
    }
}
