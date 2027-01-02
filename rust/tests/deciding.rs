//! Tests which finished list the lines of a policy and a pack become, on real files.

#[expect(dead_code, reason = "this file uses only a part of it")]
mod lists;
mod tents;

use std::collections::BTreeMap;
use std::env;
use std::ffi::OsStr;
use std::fs::{self, OpenOptions, Permissions};
use std::io::ErrorKind;
use std::mem::ManuallyDrop;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{OpenOptionsExt, PermissionsExt, symlink};
use std::path::{Path, PathBuf};
use std::process::{self, Command};

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use rustix::process::geteuid;
use serde::de::DeserializeOwned;
use serde_json::{Value, json};

use lists::raw;
use tenter::decide::{ListQuestion, PackState, Unread, read_list};
use tents::Project;

/// The policy and the finished list that both sides know.
const EXAMPLE: &str = include_str!("../../examples/list-of-the-camp.json");

/// The folder of the project in the example.
const IN_EXAMPLE: &[u8] = b"/home/me/Code/webshop";

/// What the lines of a machine gave, in the form that the files of tenter have it in.
/// All that there is none of is null.
#[derive(Debug, Default)]
struct Answer {
    list: Value,
    /// Why the policy or a pack cannot be read.
    unread: Value,
    /// Why the lines that were read give no list.
    refused: Value,
    logins: Value,
    outside: Value,
    /// The path in the `_tenter` folder of each file that was read.
    files: Vec<String>,
}

/// Returns the value that a list holds in this form.
fn taken<T: DeserializeOwned>(value: Value) -> T {
    serde_json::from_value(value).unwrap()
}

/// Returns what the lines give with only the variables given.
fn answer_to(question: &ListQuestion, variables: &BTreeMap<&str, String>) -> Answer {
    let variable = |name: &str| variables.get(name).map(|value| value.clone().into_bytes());
    let read = match read_list(question, &variable) {
        Ok(read) => read,
        Err(Unread::Refused(reason)) => {
            return Answer {
                unread: raw(reason.words()),
                ..Answer::default()
            };
        }
        Err(Unread::Unready { missing, .. }) => panic!("no copy of {missing:?}"),
    };
    let files = read.files.into_keys();
    let answer = Answer {
        logins: json!(read.agreement.logins),
        outside: json!(read.agreement.outside),
        files: files.map(|path| String::from_utf8(path).unwrap()).collect(),
        ..Answer::default()
    };
    match read.list {
        Ok(list) => Answer {
            list: json!(list),
            ..answer
        },
        Err(refused) => Answer {
            refused: raw(refused.words()),
            ..answer
        },
    }
}

/// Returns the value with the folder of the example replaced by that of the project in every text in base64.
/// Every other value stays as it is.
fn in_project(value: &Value, project: &Project) -> Value {
    match value {
        Value::String(text) => match STANDARD.decode(text) {
            Ok(decoded) => match decoded.strip_prefix(IN_EXAMPLE) {
                Some(rest) => raw([project.folder.as_os_str().as_bytes(), rest].concat()),
                None => value.clone(),
            },
            // A word, such as the kind of a place, is written as it is.
            Err(_) => value.clone(),
        },
        Value::Array(values) => values
            .iter()
            .map(|value| in_project(value, project))
            .collect(),
        Value::Object(fields) => fields
            .iter()
            .map(|(name, value)| (name.clone(), in_project(value, project)))
            .collect(),
        other => other.clone(),
    }
}

/// Runs git in the folder, with no settings of the machine.
fn git(folder: &Path, arguments: &[&str]) {
    let ended = Command::new("git")
        .args(["-c", "protocol.file.allow=always"])
        .args(arguments)
        .current_dir(folder)
        .env_clear()
        .env("PATH", env::var_os("PATH").unwrap_or_default())
        .env("HOME", folder)
        .env("GIT_CONFIG_NOSYSTEM", "1")
        .env("GIT_AUTHOR_NAME", "me")
        .env("GIT_AUTHOR_EMAIL", "me@example.com")
        .env("GIT_COMMITTER_NAME", "me")
        .env("GIT_COMMITTER_EMAIL", "me@example.com")
        .output()
        .expect("git can be started");
    assert!(ended.status.success(), "git {arguments:?}: {ended:?}");
}

/// A folder with a project, a home, a camp and folders of programs, which is gone when this is dropped.
struct Machine {
    base: PathBuf,
}

impl Drop for Machine {
    fn drop(&mut self) {
        // What is left behind lies in the system's temporary folder.
        let _ = fs::remove_dir_all(&self.base);
    }
}

impl Machine {
    /// Makes a machine with the files in the tree.
    /// A name that ends in a slash is a folder, `a -> b` is a link, and `a = b` is a second name of the file b.
    /// `\xff` in a name stands for that byte, and `BASE` in what a link holds for the machine's folder.
    /// No two machines at one time may have the same name.
    fn new(name: &str, tree: &[&str]) -> Self {
        let base = env::temp_dir().join(format!("tenter-deciding-{name}-{}", process::id()));
        match fs::remove_dir_all(&base) {
            Err(error) if error.kind() != ErrorKind::NotFound => panic!("{error}"),
            _ => {}
        }
        fs::create_dir_all(&base).unwrap();
        let base = base.canonicalize().unwrap();
        let always = ["camp/_tenter/packs/", "home/", "project/", "run/tenter/"];
        for entry in always.iter().chain(tree) {
            let (entry, target) = match entry.split_once(" -> ") {
                Some((name, target)) => (name, Some(target)),
                None => (*entry, None),
            };
            let (name, same_file) = match entry.split_once(" = ") {
                Some((name, same_file)) => (name, Some(same_file)),
                None => (entry, None),
            };
            let mut bytes = name.as_bytes().to_vec();
            while let Some(at) = bytes.windows(4).position(|part| part == br"\xff") {
                bytes.splice(at..at + 4, [0xff]);
            }
            let path = base.join(OsStr::from_bytes(&bytes));
            if name.ends_with('/') {
                fs::create_dir_all(&path).unwrap();
                continue;
            }
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            if let Some(target) = target {
                symlink(target.replace("BASE", base.to_str().unwrap()), path).unwrap();
            } else if let Some(same_file) = same_file {
                fs::hard_link(base.join(same_file), path).unwrap();
            } else {
                let mut options = OpenOptions::new();
                options.write(true).create_new(true).mode(0o755);
                options.open(path).unwrap();
            }
        }
        Self { base }
    }

    /// Returns the text with `BASE` replaced by the machine's folder.
    fn filled(&self, text: &str) -> String {
        text.replace("BASE", self.base.to_str().unwrap())
    }

    /// Returns a path in the machine in the form that a list has it in.
    fn raw(&self, path: &str) -> Value {
        raw(self.base.join(path).as_os_str().as_bytes())
    }

    /// Writes the policy and the pack.
    /// The policy starts on line 2, after its path line, and names the packs in `packs` on its last line.
    fn write(&self, asked: &Asked) {
        let tenter_folder = self.base.join("camp/_tenter");
        for (name, content) in asked.files {
            let file = tenter_folder.join(name);
            fs::create_dir_all(file.parent().unwrap()).unwrap();
            fs::write(file, content).unwrap();
        }
        let policy = format!(
            "path: ..\n{}\npacks: [{}]\n",
            self.filled(asked.policy),
            asked.packs
        );
        fs::write(tenter_folder.join("policy.yaml"), policy).unwrap();
        fs::write(tenter_folder.join("packs/default.yaml"), "commands: []\n").unwrap();
        let pack = match std::str::from_utf8(asked.pack) {
            Ok("") => b"commands: []\n".to_vec(),
            Ok(text) => self.filled(text).into_bytes(),
            Err(_) => asked.pack.to_vec(),
        };
        fs::write(tenter_folder.join("packs/pack.yaml"), pack).unwrap();
    }

    /// Writes the policy and the pack, and returns what they give.
    fn ask(&self, asked: &Asked) -> Answer {
        self.write(asked);
        let start_folder = match asked.start {
            Some(start) => self.raw(start),
            None => raw("/home/me/Søk_1"),
        };
        let question = ListQuestion {
            tenter_folder: taken(self.raw("camp/_tenter")),
            project_folder: taken(self.raw("project")),
            start_folder: taken(start_folder),
            runtime_folder: taken(self.raw("run/tenter")),
            user: taken(raw("me")),
            only_write: asked.only_write.map(|folder| vec![taken(self.raw(folder))]),
            without: Vec::new(),
            own_programs: asked.own.iter().map(|own| taken(self.raw(own))).collect(),
            systemd_run: asked.systemd_run.map(|program| taken(self.raw(program))),
            false_key: asked.false_key.map(|key| taken(raw(key))),
            with_uncopied: asked.with_uncopied,
            looser: None,
        };
        let folders = [
            "guard/first",
            "bin2/shut",
            "scripts",
            "bin2",
            "bin1",
            "bin3",
            "none",
        ];
        let folders = folders.map(|folder| format!("BASE/{folder}"));
        let path = format!("relative::{}", folders.join(":"));
        let usual = [("HOME", "BASE/home"), ("PATH", &path), ("EDITOR", "vi")];
        // One that is given takes the place of a usual one.
        let variables = usual.iter().chain(asked.variables);
        let variables = variables
            .map(|&(name, value)| (name, self.filled(value)))
            .collect();
        let set_rights = |folder: Option<&str>, rights| {
            if let Some(folder) = folder {
                let folder = self.base.join(folder);
                fs::set_permissions(folder, Permissions::from_mode(rights)).unwrap();
            }
        };
        set_rights(asked.unsearchable, 0o400);
        set_rights(asked.unreadable, 0);
        let answer = answer_to(&question, &variables);
        // The folder's removal at the end needs the right again.
        set_rights(asked.unsearchable.or(asked.unreadable), 0o755);
        answer
    }

    /// Returns a text of an answer, with the machine's folder left out of it and the two files under their short names.
    fn short(&self, text: &Value) -> String {
        let text = read(text);
        let base = format!("{}/", self.base.display());
        text.replace(&format!("{base}camp/_tenter/policy.yaml"), "policy")
            .replace(&format!("{base}camp/_tenter/packs/pack.yaml"), "pack")
            .replace(&base, "")
    }

    /// Returns each place of the list as its kind, its path in the machine and the line that decided it.
    fn describe(&self, list: &Value) -> Vec<String> {
        let places = list["places"].as_array().unwrap();
        places
            .iter()
            .map(|place| {
                let kind = place["kind"].as_str().unwrap();
                let mut text = format!("{kind} {}", self.short(&place["path"]));
                let decider = &place["decider"];
                if !decider.is_null() {
                    let file = self.short(&decider["file"]);
                    text += &format!(" {file}:{}", decider["line"]);
                }
                text
            })
            .collect()
    }
}

/// What a machine is asked about.
#[derive(Clone, Copy)]
struct Asked<'a> {
    policy: &'a str,
    pack: &'a [u8],
    packs: &'a str,
    /// A folder in the machine that is given with `--write`.
    only_write: Option<&'a str>,
    /// A program in the machine that tenter itself starts.
    own: Option<&'a str>,
    /// A program in the machine that stands in for `systemd-run`.
    systemd_run: Option<&'a str>,
    /// Each file that is written in the camp's `_tenter`, with what it holds.
    files: &'a [(&'a str, &'a str)],
    /// The variables that the program has beside `HOME`, `PATH` and `EDITOR`.
    variables: &'a [(&'a str, &'a str)],
    false_key: Option<&'a str>,
    with_uncopied: bool,
    /// A folder in the machine that the tent is started in, in place of one that is on no machine.
    start: Option<&'a str>,
    /// A folder in the machine that can be listed, and not searched.
    unsearchable: Option<&'a str>,
    /// A folder in the machine that gives no right at all. Only one of the two can be given.
    unreadable: Option<&'a str>,
}

const ASKED: Asked = Asked {
    policy: "",
    pack: b"",
    packs: "pack",
    only_write: None,
    own: None,
    systemd_run: None,
    files: &[],
    variables: &[],
    false_key: None,
    with_uncopied: false,
    start: None,
    unsearchable: None,
    unreadable: None,
};

/// Returns each variable or place of an answer as the texts of its two fields.
fn pairs(all: &Value, first: &str, second: &str) -> Vec<(String, String)> {
    let all = all.as_array().unwrap().iter();
    all.map(|one| (read(&one[first]), read(&one[second])))
        .collect()
}

/// Returns the text that stands in base64 in an answer, with `\xff` for each byte that is part of no character.
fn read(text: &Value) -> String {
    let decoded = STANDARD.decode(text.as_str().unwrap()).unwrap();
    let mut read = String::new();
    for chunk in decoded.utf8_chunks() {
        read += chunk.valid();
        for byte in chunk.invalid() {
            read += &format!("\\x{byte:02x}");
        }
    }
    read
}

#[test]
#[rustfmt::skip]
fn takes_the_most_precise_and_then_the_strictest_line() {
    // Each row holds its name, the tree, the policy, the pack, the places beside the camp's own _tenter,
    // and a part of each warning.
    type Row<'a> = (&'a str, &'a [&'a str], &'a str, &'a str, &'a [&'a str], &'a [&'a str]);
    let cases: &[Row] = &[
        ("nested folders", &["project/web/private/"],
            "write: [./web]\nread: [.]\nexclude: [./web/private]", "",
            &["read project policy:3", "write project/web policy:2", "closed-folder project/web/private policy:4"], &[]),
        ("equal lines", &["project/a/", "project/b"],
            "write: [., ./a]\nread: [./a, ./b]\nexclude: [./b]", "write: [BASE/project/a]",
            &["write project policy:2", "read project/a policy:3", "closed-file project/b policy:4"], &[]),
        ("scripts", &["project/scripts/", "tools/"],
            "write: [.]\nscripts: [./scripts, BASE/tools]", "",
            &["write project policy:2", "read tools policy:3"], &[]),
        ("sockets", &["project/work/service/sub/", "project/both/", "project/shut/"],
            "write: [., ./both, ./new]\nread: [./both, ./work/service/sub]\nexclude: [./shut]\n\
             sockets: [./work/service, ./both, ./shut, ./new, ./gone]", "",
            &["write project policy:2", "sockets project/both policy:5", "sockets project/new policy:5",
                "closed-folder project/shut policy:4", "sockets project/work/service policy:5"], &[]),
        ("star over protected names", &["project/.git/", "project/.tenter/", "project/.vscode/", "project/a/"],
            "write: ['./*']", "",
            &["locked project/.git policy:2", "locked project/.vscode policy:2", "write project/a policy:2"], &[]),
        ("star before protected names",
            &["project/.vscode/x", "project/.vscode/y", "project/_tenter/x", "project/a/x", "project/a/c -> ../.vscode"],
            "write: ['./*/x', './*/c/y']\nread: [.]", "",
            &["read project policy:3", "write project/a/x policy:2"], &[]),
        ("star in protected names that are listed, or outside the policy's folders",
            &["project/.vscode/x", "home/.claude/x", "certs/.vscode/x"],
            "write: [., .vscode, 'BASE/project/.vscode/*', '~/.claude/*']",
            "write: [BASE/certs, 'BASE/certs/.vscode/*']",
            &["write certs pack:1", "write home/.claude/x policy:2", "write project policy:2"], &[]),
        ("open folder in a closed one", &["project/shut/open/"],
            "write: [., ./shut/open]\nexclude: [./shut]", "",
            &["write project policy:2", "closed-folder project/shut policy:3", "write project/shut/open policy:2"], &[]),
        ("links",
            &["home/shared -> ../step", "step -> data", "data/a/", "project/in -> ../more", "more/", "home/ring -> ring"],
            "read: [., ~/shared/a, ./in, ~/ring]", "",
            &["read data/a policy:2", "link home/shared policy:2", "read more policy:2", "read project policy:2",
                "link step policy:2"], &[]),
        ("star", &["project/a/x.pem", "project/a/y", "project/.git/x.pem", "project/deep/er/x.pem",
                "project/shut/x.pem", "project/shut/doc/", "project/b/doc/", "project/linked -> b", "project/data/",
                "project/shut/x -> ../data"],
            "write: [.]\nread: ['./*/doc', './*/x']\nexclude: ['./*/x.*', ./shut]", "",
            &["write project policy:2", "locked project/.git", "closed-file project/a/x.pem policy:4",
                "read project/b/doc policy:3", "read project/data policy:3", "closed-folder project/shut policy:4",
                "read project/shut/doc policy:3", "link project/shut/x policy:3"], &[]),
        ("star that closes what a line opens in a closed folder", &["project/a/b/c/f"],
            "write: [., ./a/b/c]\nexclude: [./a/b, './*/b/c']", "",
            &["write project policy:2", "closed-folder project/a/b policy:3"], &[]),
        ("star that holds to reading what a line opens in a closed folder", &["project/a/b/c/f"],
            "write: [., ./a/b/c]\nread: ['./*/b/c']\nexclude: [./a/b]", "",
            &["write project policy:2", "closed-folder project/a/b policy:4", "read project/a/b/c policy:3"], &[]),
        ("star that opens a folder in a closed one", &["project/a/b/c/f"],
            "write: [.]\nread: ['./*/b/c']\nexclude: [./a/b]", "",
            &["write project policy:2", "closed-folder project/a/b policy:4", "read project/a/b/c policy:3"], &[]),
        ("bare names", &["project/.env", "project/a/k.pem", "project/.git/k.pem", "project/hub.git/k.pem",
                "project/shut/.env", "project/keys", "certs/c.pem", "certs/.git/", "certs/.vscode/", "certs/.tenter/"],
            "write: [.]\nexclude: [.env, '*.pem', ./shut, keys/]", "write: [BASE/certs]",
            &["write certs pack:1", "locked certs/.git", "closed-folder certs/.tenter", "write project policy:2",
                "closed-file project/.env policy:3", "locked project/.git", "closed-file project/a/k.pem policy:3",
                "closed-file project/hub.git/k.pem policy:3", "closed-folder project/shut policy:3"], &[]),
        ("protected names", &["project/.git/", "project/.idea/", "project/.vscode/", "project/sub/.vscode/",
                "project/sub/.git", "project/_tenter/.vscode/", "project/.tenter/", "project/.codex/", "home/.claude/"],
            "write: [., .vscode, .codex, ~/.claude]", "",
            &["write home/.claude policy:2", "write project policy:2", "locked project/.git", "locked project/.idea",
                "closed-folder project/.tenter", "locked project/_tenter", "locked project/sub/.git"], &[]),
        ("--write", &["project/fix/.env", "project/fix/.git/", "project/other/.vscode/", "home/own/",
                "home/cache/sub/"],
            "write: [., .vscode, ~/own, ~/cache/sub]\nexclude: [.env]", "write: [~/cache]",
            &["write home/cache pack:1", "read home/own policy:2", "read project policy:2",
                "write project/fix policy:2", "closed-file project/fix/.env policy:3", "locked project/fix/.git"], &[]),
        ("names of any bytes", &["project/a\\xff\n/.env", "project/s*[r/.git/"],
            "write: [.]\nexclude: [.env]", "",
            &["write project policy:2", "closed-file project/a\\xff\n/.env policy:3", "locked project/s*[r/.git"], &[]),
        ("links under exclude", &["project/a.pem -> data/a", "project/data/a", "project/b.pem -> ../certs/b",
                "certs/b", "certs/c", "project/c.pem -> /tmp", "project/d.pem -> gone", "project/e.pem -> kept",
                "project/kept/.git/", "project/kept/x/y", "project/named -> ../certs/c", "project/both.pem -> own",
                "project/own", "project/f -> ../run",
                // The link leads to where only another user can look.
                "project/star/k.key", "project/star/z.key -> /proc/1/cwd"],
            "write: [.]\nread: ['./*/x']\nexclude: ['*.pem', ./named, ./own, './f/*', './star/*.key']",
            "read: [BASE/certs]",
            &["read certs pack:1", "closed-file certs/c policy:4", "write project policy:2",
                "closed-file project/data/a policy:4", "closed-folder project/kept policy:4",
                "read project/kept/x policy:3",
                "closed-file project/own policy:4", "closed-file project/star/k.key policy:4"],
            &["project/named to certs/c, which is closed only while",
                "project/f to run/tenter, which tenter makes",
                "project/a.pem to project/data/a, which is closed only while",
                "project/b.pem to certs/b, which is left open",
                "project/c.pem to /tmp, which tenter makes",
                "project/e.pem to project/kept, which is closed only while"]),
        ("second names that are closed or locked too, or not reached",
            &["project/.env", "project/a/.env = project/.env", "project/shut/s", "unseen = project/shut/s",
                "project/.git/HEAD", "project/.git/refs/",
                "project/.git/objects/ab/0123456789abcdef0123456789abcdef012345",
                "project/copy = project/.git/objects/ab/0123456789abcdef0123456789abcdef012345",
                "project/.git/objects/pack/multi-pack-index", "project/index = project/.git/objects/pack/multi-pack-index",
                "project/.git/objects/info/packs", "project/packs = project/.git/objects/info/packs",
                "project/.git/objects/pack/tmp_pack_x", "project/unfinished = project/.git/objects/pack/tmp_pack_x",
                "project/.git/config", "project/b/.git/config = project/.git/config",
                "seen/config = project/.git/config"],
            "write: [.]\nread: [BASE/seen]\nexclude: [.env, ./shut]", "",
            &["write project policy:2", "locked project/.claude", "locked project/.codex",
                "closed-file project/.env policy:4", "locked project/.git", "locked project/.githooks",
                "locked project/.husky", "locked project/.idea", "locked project/.vscode",
                "closed-file project/a/.env policy:4", "locked project/b/.git", "closed-folder project/shut policy:4",
                "read seen policy:3"],
            &["can change 4 files open only for reading, such as project/.git/objects/ab/"]),
        // One file also has a name in a store that the tent lacks, another has the same place in both folders,
        // and a third has its other name in a store that is a cache.
        ("files that a package manager shares",
            &["store/six", "kept/.venv/lib/six.py = store/six", "project/.venv/bin/six = store/six",
                "kept/.venv/lib/one.py", "project/.venv/lib/one.py = kept/.venv/lib/one.py",
                "project/build/a", "project/build/deps/b = project/build/a",
                "home/.cache/uv/archive-v0/Ab1/six.py",
                "kept/.venv/lib/python3.12/site-packages/six.py = home/.cache/uv/archive-v0/Ab1/six.py"],
            "write: [.]\nread: [BASE/kept]", "cache: [~/.cache/uv]",
            &["write home/.cache/uv pack:1", "read kept policy:3", "write project policy:2"],
            &["can change 3 files open only for reading, \
               such as kept/.venv/lib/one.py by its second name project/.venv/lib/one.py, \
               and 1 file that also has a name outside what this tent opens, such as project/.venv/bin/six: "]),
        ("files that are installed tools too",
            &["tools/ruff", "project/.venv/bin/ruff = tools/ruff", "tools/six", "project/.venv/lib/six.py = tools/six",
                "project/build/a", "project/build/deps/b = project/build/a"],
            "write: [.]", "",
            &["write project policy:2"],
            &["can change 2 files that also have a name outside what this tent opens, such as project/.venv/bin/ruff: "]),
        ("files put in", &["home/.example -> dots", "home/dots/", "project/login.json", "project/shut/login.json",
                "camp/_tenter/files/a", "camp/_tenter/packs/pack/b"],
            "write: [.]\nexclude: [./shut, login.json]\nfiles: {./login.json: a, ~/.example/new: a}",
            "files: {BASE/project/shut/login.json: b}",
            &["link home/.example policy:4", "put-in home/dots/new policy:4", "write project policy:2",
                "put-in project/login.json policy:4", "closed-folder project/shut policy:3",
                "put-in project/shut/login.json pack:1"], &[]),
        ("protected name that is a link in a folder for reading", &["project/.vscode -> ../editor", "editor/"],
            "read: [.]", "",
            &["read project policy:2"], &[]),
        ("caches", &["home/around/.git/", "home/around/cache/.git/", "home/both/.git/", "home/cache/.git/",
                "home/cache/deep/_tenter/", "home/cache/deep/.tenter/", "home/cache/mine/.git/", "home/cache/mine/.vscode/",
                "home/cache/seen/.tenter/", "home/cache/shut/", "home/cache/theirs/a/.git/", "home/cache/theirs/.vscode/",
                "project/cache/.git/"],
            "write: [., ~/cache/mine, ~/both]\nexclude: [~/cache/shut]",
            "cache: [~/cache, ~/around/cache, ~/both, BASE/project/cache]\nwrite: [~/around, ~/cache/theirs]\n\
             read: [~/cache/seen]",
            &["write home/around pack:2", "locked home/around/.git", "write home/both policy:2", "locked home/both/.git",
                "write home/cache pack:1", "locked home/cache/mine/.git", "locked home/cache/mine/.vscode",
                "read home/cache/seen pack:3", "closed-folder home/cache/seen/.tenter",
                "closed-folder home/cache/shut policy:3", "locked home/cache/theirs/a/.git", "write project policy:2",
                "locked project/cache/.git"], &[]),
        ("camp in a cache", &["camp/.tenter/log", "camp/sub/.tenter/"], "", "cache: [BASE/camp]",
            &["write camp pack:1", "closed-folder camp/.tenter", "locked camp/_tenter"], &[]),
        ("_tenter under exclude", &["camp/sub/_tenter/"], "write: [BASE/camp]\nexclude: [_tenter]", "",
            &["write camp policy:2", "closed-folder camp/_tenter policy:3",
                "closed-folder camp/sub/_tenter policy:3"], &[]),
        ("--write beside a cache", &["project/fix/", "home/cache/sub/.git/"],
            "write: [., ~/cache/sub]", "cache: [~/cache]",
            &["write home/cache pack:1", "locked home/cache/sub/.git", "read project policy:2",
                "write project/fix policy:2"], &[]),
        ("links that lead out", &["project/out -> ../beside", "beside/", "project/in -> sub/x", "project/sub/",
                "project/missing -> new/../../beside", "project/shut -> closed/x", "project/closed/",
                "project/hooks -> .git/hooks", "project/.git/out -> /", "project/tmp -> /tmp/x",
                "project/read -> ../library/x", "library/out -> ../beside", "home/cache/out -> ../../beside",
                "project/proc -> /proc/self/cwd/x",
                // Links that lead through folders, and a link, that the first of them has gone through.
                "project/first -> sub/on/x", "project/second -> sub/on/y", "project/sub/on -> ../../beside",
                "project/third -> BASE/project/sub/on", "project/last -> BASE/beside/z",
                "project/inside -> BASE/project/sub/x"],
            "write: [.]\nread: [BASE/library]\nexclude: [./closed]", "cache: [~/cache]",
            &["write home/cache pack:1", "read library policy:3", "write project policy:2", "locked project/.git",
                "closed-folder project/closed policy:4"], &[]),
    ];
    // The caches of each row that are not searched, and what is searched in them though it is no place.
    let unsearched = |name| -> [&[&str]; 2] {
        match name {
            "caches" => [&["home/around/cache", "home/cache"], &["home/cache/mine", "home/cache/theirs"]],
            "camp in a cache" => [&["camp"], &[]],
            "--write beside a cache" => [&["home/cache"], &["home/cache/sub"]],
            "links that lead out" => [&["home/cache"], &[]],
            "files that a package manager shares" => [&["home/.cache/uv"], &[]],
            _ => [&[], &[]],
        }
    };
    for (number, &(name, tree, policy, pack, places, warnings)) in cases.iter().enumerate() {
        let machine = Machine::new(&format!("precise-{number}"), tree);
        let only_write = name.starts_with("--write").then_some("project/fix");
        let answer = machine.ask(&Asked { policy, pack: pack.as_bytes(), only_write, ..ASKED });
        let list = &answer.list;
        assert!(!list.is_null(), "{name}: {answer:?}");
        let own = "locked camp/_tenter";
        let names_own = places.iter().any(|place| place.contains(" camp/_tenter"));
        let want = if names_own { places.to_vec() } else { [&[own], places].concat() };
        assert_eq!(machine.describe(list), want, "{name}");
        for (field, want) in ["caches", "opened_in_caches"].into_iter().zip(unsearched(name)) {
            let got: Vec<String> = list[field].as_array().unwrap().iter().map(|path| machine.short(path)).collect();
            assert_eq!(got, want, "{name}: {field}");
        }
        if name == "links that lead out" {
            let got = list["links_out"].as_array().unwrap().iter();
            let got: Vec<_> = got.map(|link| (machine.short(&link["path"]), machine.short(&link["leads_to"]))).collect();
            let want = [("project/first", "beside/x"), ("project/hooks", "project/.git/hooks"),
                ("project/last", "beside/z"), ("project/missing", "beside"), ("project/out", "beside"),
                ("project/proc", "/proc/self/cwd/x"), ("project/second", "beside/y"),
                ("project/shut", "project/closed/x"), ("project/sub/on", "beside"), ("project/third", "beside"),
                ("project/tmp", "/tmp/x")];
            assert_eq!(got, want.map(|(path, leads_to)| (path.to_owned(), leads_to.to_owned())));
        }
        let widest = list["widest"].as_array().unwrap().iter();
        for place in widest.filter(|place| place["kind"] == "put-in") {
            assert_eq!(place["content"], "", "{name}: {place}");
        }
        let told: Vec<String> = list["warnings"].as_array().unwrap().iter().map(|w| machine.short(w)).collect();
        assert_eq!(told.len(), warnings.len(), "{name}: {told:?}");
        for (warning, part) in told.iter().zip(warnings) {
            assert!(warning.contains(part), "{name}: {warning}");
        }
    }
}

#[test]
fn makes_or_skips_missing_folders() {
    let tree = [
        "project/a/",
        "project/.git/",
        "project/file",
        "project/b -> a",
        "project/.vscode -> a",
        "project/.tenter/",
        "project/_tenter/",
        "project/.codex/",
        "home/lib/",
        "home/there",
        "seen/",
    ];
    let machine = Machine::new("missing", &tree);
    let answer = machine.ask(&Asked {
        policy: "write: [., ./new/deep, ~/cache, .vscode, ~/lib, .codex]\n\
                 read: [./absent, BASE/seen, ./new]\n\
                 exclude: [\"./*/private/\", ./shut/, ./gone, nothing/, BASE/seen/private/, ~/shut-cache, lib, new, .codex, ./shut-lock, named-lock]\n\
                 sockets: [./.git]",
        pack: b"write: [~/shut-cache]\ncache: [~/fetched, BASE/project/a]\n\
                lock-files: [~/there, ~/lock, BASE/project/shut-lock, BASE/project/named-lock]",
        ..ASKED
    });
    let list = &answer.list;
    assert!(!list.is_null(), "{answer:?}");
    let places = [
        "locked camp/_tenter",
        "write home/cache policy:2",
        "write home/fetched pack:2",
        "write home/lock pack:3",
        "write home/there pack:3",
        "write project policy:2",
        "closed-folder project/.codex policy:4",
        "locked project/.git",
        "closed-folder project/.tenter",
        "locked project/_tenter",
        "closed-folder project/a/private policy:4",
        "closed-file project/named-lock policy:4",
        "closed-folder project/new policy:4",
        "write project/new/deep policy:2",
        "closed-folder project/shut policy:4",
        "closed-file project/shut-lock policy:4",
        "read seen policy:3",
    ];
    assert_eq!(machine.describe(list), places);
    let texts = |key: &str, field: &str| -> Vec<String> {
        let all = list[key].as_array().unwrap().iter();
        all.map(|one| machine.short(&one[field])).collect()
    };
    let to_make = [
        "project/new/deep",
        "home/cache",
        "home/shut-cache",
        "home/fetched",
        "project/a/private",
        "project/shut",
    ];
    assert_eq!(texts("folders_to_make", "path"), to_make);
    let files_to_make = ["home/lock", "project/named-lock", "project/shut-lock"];
    assert_eq!(texts("files_to_make", "path"), files_to_make);
    let skipped = [
        "./absent",
        "./gone",
        "nothing/",
        "~/lib",
        "project/named-lock",
        "./new",
        ".codex",
        "seen/private/",
        "project/.git",
    ];
    assert_eq!(texts("skipped", "text"), skipped);
    let closed = &texts("skipped", "reason")[3];
    assert!(closed.contains("exclude: lib (policy:4)"), "{closed}");
}

/// The protected names that are folders, in the order that a list has them in.
const FOLDERS: [&str; 6] = [
    ".claude",
    ".codex",
    ".vscode",
    ".idea",
    ".husky",
    ".githooks",
];

/// Returns the place of each folder that the list has made by tenter's own rule, as `describe` does.
fn held_in(machine: &Machine, list: &Value) -> Vec<String> {
    let places = machine.describe(list);
    let to_make = list["folders_to_make"].as_array().unwrap().iter();
    to_make
        .filter(|folder| folder["decider"].is_null())
        .map(|folder| {
            let path = machine.short(&folder["path"]);
            let mut places = places.iter();
            let place = places.find(|place| place.split(' ').nth(1) == Some(&path));
            place
                .unwrap_or_else(|| panic!("no place at {path}"))
                .clone()
        })
        .collect()
}

/// Returns the places that lock each of the names at the top.
fn locked_at(top: &str, names: &[&str]) -> Vec<String> {
    let names = names.iter();
    names.map(|name| format!("locked {top}/{name}")).collect()
}

#[test]
fn holds_the_protected_folders_that_are_missing_at_the_top_of_a_checkout() {
    let tree = [
        "project/main/.git/HEAD",
        "project/main/.git/objects/",
        "project/main/.git/refs/",
        "project/main/.git/worktrees/tree/",
        "project/main/.idea/",
        "project/main/deep/",
        "project/tree/",
        "project/plain/",
        "seen/.git/HEAD",
        "seen/.git/objects/",
        "seen/.git/refs/",
        "certs/.git/HEAD",
        "certs/.git/objects/",
        "certs/.git/refs/",
        "project/settings -> main/.githooks",
        "project/hidden -> tree/.idea",
        "project/veiled -> main/.codex",
        "project/way -> tree",
    ];
    let machine = Machine::new("held", &tree);
    let written = [
        (
            "project/tree/.git",
            "gitdir: BASE/project/main/.git/worktrees/tree\n",
        ),
        ("project/main/.git/worktrees/tree/commondir", "../..\n"),
        (
            "project/main/.git/worktrees/tree/gitdir",
            "BASE/project/tree/.git\n",
        ),
    ];
    for (name, content) in written {
        fs::write(machine.base.join(name), machine.filled(content)).unwrap();
    }
    let missing_in_main = [".claude", ".codex", ".vscode", ".husky", ".githooks"];
    let in_both = [
        locked_at("project/main", &missing_in_main),
        locked_at("project/tree", &FOLDERS),
    ]
    .concat();
    let usual = Asked {
        policy: "write: [.]\nread: [BASE/seen]",
        pack: b"write: [BASE/certs]",
        ..ASKED
    };
    let check = |name: &str, asked: Asked, want: &[String]| {
        let answer = machine.ask(&asked);
        assert!(!answer.list.is_null(), "{name}: {answer:?}");
        assert_eq!(held_in(&machine, &answer.list), want, "{name}");
        answer.list
    };

    let list = check("a repository and a worktree", usual, &in_both);
    let places = machine.describe(&list);
    assert!(places.contains(&"locked project/main/.idea".to_owned()));
    assert_eq!(list["notes"], json!([]));
    check(
        "all open only for reading",
        Asked {
            policy: "read: [.]",
            ..usual
        },
        &[],
    );
    check(
        "a top that --write leaves out",
        Asked {
            only_write: Some("project/tree"),
            ..usual
        },
        &locked_at("project/tree", &FOLDERS),
    );
    let list = check(
        "names that lines open and close",
        Asked {
            policy: "write: [., .husky, .vscode]\n\
                     exclude: [.claude, './*/.cod*', ./way/.githook*, ./none, ./settings, hidden]",
            ..usual
        },
        &[
            "closed-folder project/main/.claude policy:3",
            "closed-folder project/main/.codex policy:3",
            "closed-folder project/main/.githooks policy:3",
            "closed-folder project/tree/.claude policy:3",
            "closed-folder project/tree/.codex policy:3",
            "closed-folder project/tree/.idea policy:3",
            "closed-folder project/tree/.githooks policy:3",
        ]
        .map(str::to_owned),
    );
    let skipped = list["skipped"].as_array().unwrap().iter();
    let mut skipped: Vec<String> = skipped.map(|line| read(&line["text"])).collect();
    skipped.sort();
    assert_eq!(skipped, ["./none", ".husky", ".vscode"]);
    let warnings = list["warnings"].as_array().unwrap();
    assert_eq!(warnings.len(), 3, "{warnings:?}");

    let main = machine.base.join("project/main");
    let set_rights = |folder: &Path, rights| {
        fs::set_permissions(folder, Permissions::from_mode(rights)).unwrap();
    };
    set_rights(&main, 0o555);
    check("a top without the right to write", usual, &in_both);
    set_rights(&main, 0o755);

    // One has the mark of tenter, and the other is the user's own.
    for (name, rights) in [(".codex", 0o1755), (".claude", 0o755)] {
        fs::create_dir(main.join(name)).unwrap();
        set_rights(&main.join(name), rights);
    }
    let want = [
        locked_at(
            "project/main",
            &[".codex", ".vscode", ".husky", ".githooks"],
        ),
        locked_at("project/tree", &FOLDERS),
    ]
    .concat();
    let read_too = Asked {
        policy: "write: [.]\nread: [BASE/seen, ./main/.codex]",
        ..usual
    };
    let list = check("empty folders with and without the mark", read_too, &want);
    let places = machine.describe(&list);
    assert!(places.contains(&"locked project/main/.claude".to_owned()));

    let mut veiled = want.clone();
    veiled[0] = "closed-folder project/main/.codex policy:3".to_owned();
    check(
        "a link to a folder with the mark",
        Asked {
            policy: "write: [.]\nexclude: [veiled]",
            ..usual
        },
        &veiled,
    );
    let answer = machine.ask(&Asked {
        only_write: Some("project/main/.codex"),
        ..usual
    });
    assert!(!answer.refused.is_null(), "{answer:?}");
    let refused = read(&answer.refused);
    assert!(refused.contains("it does not exist"), "{refused}");
}

#[test]
fn holds_only_so_many_checkouts_that_are_not_around_the_start_folder() {
    let machine = Machine::new("many-held", &["project/pem/"]);
    let others: Vec<String> = (1..=22).map(|at| format!("project/r{at:02}")).collect();
    let around = ["project/z", "project/z/inner"].map(str::to_owned);
    for top in others.iter().chain(&around) {
        let git_folder = machine.base.join(top).join(".git");
        for name in ["objects", "refs"] {
            fs::create_dir_all(git_folder.join(name)).unwrap();
        }
        fs::write(git_folder.join("HEAD"), "").unwrap();
    }
    let with_mark = machine.base.join("project/r22/.vscode");
    fs::create_dir(&with_mark).unwrap();
    fs::set_permissions(&with_mark, Permissions::from_mode(0o1755)).unwrap();
    let asked = Asked {
        policy: "write: [.]\nexclude: ['*.pem']",
        start: Some("project/z/inner"),
        ..ASKED
    };
    // Those around the start folder and the folder with the mark are held whatever the limits say.
    let check = |held: usize| {
        let list = machine.ask(&asked).list;
        let mut want: Vec<String> = others[..held]
            .iter()
            .chain(&around)
            .flat_map(|top| locked_at(top, &FOLDERS))
            .collect();
        want.push("locked project/r22/.vscode".to_owned());
        want.sort();
        let mut got = held_in(&machine, &list);
        got.sort();
        assert_eq!(got, want);
        let notes = list["notes"].as_array().unwrap();
        assert_eq!(notes.len(), 1);
        let left_out = format!("{}, the first of them {}", 22 - held, others[held]);
        let note = machine.short(&notes[0]);
        assert!(note.contains(&left_out), "{note}");
        list
    };
    assert_eq!(check(20)["warnings"], json!([]));
    // Beside _tenter, the project, 24 git folders and the one with the mark, there are then 987 places.
    for at in 0..960 {
        fs::write(machine.base.join(format!("project/pem/{at}.pem")), "").unwrap();
    }
    let list = check(2);
    // Six folders are then held in each of the two checkouts around the start folder and of two others.
    let warnings = list["warnings"].as_array().unwrap();
    assert_eq!(warnings.len(), 1, "{warnings:?}");
    let warning = machine.short(&warnings[0]);
    assert!(
        warning.starts_with("this tent has 1011 places,"),
        "{warning}"
    );
}

#[test]
#[rustfmt::skip]
fn settles_programs_and_variables() {
    let tree = [
        "bin1/shared", "bin1/tool -> ../opt/tool", "opt/tool", "bin2/other", "bin3/unlisted", "scripts/tool",
        "guard/first/shared", "guard/first/only", "bin2/shut/tool", "scripts/only",
    ];
    let machine = Machine::new("programs", &tree);
    let answer = machine.ask(&Asked {
        policy: "read: [BASE/bin2]\n\
                 scripts: [BASE/scripts]\n\
                 commands: [tool, gone, only]\n\
                 env: [EDITOR, NOT_SET, \"A=~/x\", \"NAME=${folder-as-name}\", BOTH=policy]\n\
                 network: [NRK.no]\n\
                 exclude: [shut]\n\
                 outside: {use: tool -x, any: {doorman: BASE/opt/tool}}",
        pack: b"commands: [shared]\nenv: ['A=~/x', BOTH=pack, NOT_SET=pack]\nnetwork: [nrk.no, 'nrk.no:80']\nexclude: [BASE/guard]\noutside: {none: gone}",
        packs: "pack, second",
        files: &[("packs/second.yaml", "commands: [shared]\nenv: [BOTH=second, NOT_SET=pack]")],
        ..ASKED
    });
    let list = &answer.list;
    assert!(!list.is_null(), "{answer:?}");
    let places = [
        "read bin1/shared pack:1", "link bin1/tool policy:4", "read bin2 policy:2", "closed-folder bin2/shut policy:7",
        "locked camp/_tenter", "read guard/first/only policy:4", "read opt/tool policy:4", "read scripts policy:3",
    ];
    assert_eq!(machine.describe(list), places);
    let at = |path: &str| machine.filled(&format!("BASE/{path}"));
    let programs = [("only", "guard/first/only"), ("shared", "bin1/shared"), ("tool", "bin1/tool")];
    let programs = programs.map(|(name, path)| (name.to_owned(), at(path)));
    assert_eq!(pairs(&list["programs"], "name", "path"), programs);
    let outside = |file: &str, name: &str, words: &[&str], takes_arguments: bool, program: Option<&str>| {
        json!({
            "file": machine.raw(&format!("camp/_tenter/{file}.yaml")),
            "name": raw(name),
            "words": words.iter().map(|word| raw(*word)).collect::<Value>(),
            "takes_arguments": takes_arguments,
            "program": program.map(|path| machine.raw(path)),
        })
    };
    let tool = at("opt/tool");
    // What the tent closes is no matter outside it, so the first one in PATH counts.
    let want = json!([
        outside("policy", "use", &["tool", "-x"], false, Some("bin2/shut/tool")),
        outside("policy", "any", &[&tool], true, Some("opt/tool")),
        outside("packs/pack", "none", &["gone"], false, None),
    ]);
    assert_eq!(list["outside"], want);
    assert_eq!(answer.outside, want);
    let search_path: Vec<String> = list["search_path"].as_array().unwrap().iter().map(read).collect();
    assert_eq!(search_path, ["bin1", "guard/first", "bin2", "scripts"].map(at));
    let network: Vec<(String, u64, String, u64)> = list["network"].as_array().unwrap().iter()
        .map(|open| {
            let file = machine.short(&open["decider"]["file"]);
            (read(&open["host"]), open["port"].as_u64().unwrap(), file, open["decider"]["line"].as_u64().unwrap())
        })
        .collect();
    let nrk = |port, file: &str, line| ("nrk.no".to_owned(), port, file.to_owned(), line);
    assert_eq!(network, [nrk(443, "policy", 6), nrk(80, "pack", 3)]);
    assert_eq!(list["every_address"], false);
    let proxy = "http://127.0.0.1:28128";
    let direct = "localhost,127.0.0.1,::1";
    let home = at("home");
    let under_home = at("home/x");
    let variables = [
        ("HOME", home.as_str()), ("USER", "me"), ("LANG", "C.UTF-8"),
        ("HTTPS_PROXY", proxy), ("HTTP_PROXY", proxy), ("NO_PROXY", direct),
        ("https_proxy", proxy), ("http_proxy", proxy), ("no_proxy", direct),
        ("EDITOR", "vi"), ("A", under_home.as_str()), ("NAME", "-home-me-S-k-1"),
        ("BOTH", "policy"), ("NOT_SET", "pack"),
    ];
    let variables = variables.map(|(name, value)| (name.to_owned(), value.to_owned()));
    assert_eq!(pairs(&list["environment"], "name", "value"), variables);
    let skipped = pairs(&list["skipped"], "key", "text");
    assert!(skipped.contains(&("commands".to_owned(), "gone".to_owned())), "{skipped:?}");
}

#[test]
#[rustfmt::skip]
fn takes_addresses_with_rules_and_their_logins() {
    let tree = ["real/login.json", "home/.example -> ../real", "home/beside/", "project/fix/", "bin1/renewer"];
    let machine = Machine::new("addresses", &tree);
    let answer = machine.ask(&Asked {
        policy: "write: [.]\n\
                 read: [~/beside]\n\
                 exclude: [~/.example/login.json]\n\
                 network:\n  \
                   - example.com\n  \
                   - {address: open.example.com, via: OPEN_URL, allow: [POST /b, GET /a, GET /a]}\n  \
                   - address: login.example.com\n    \
                     via: LOGIN_URL\n    \
                     allow: [GET /]\n    \
                     login: {file: ~/.example/login.json, key: token, adds: {X-B: b, X-A: a.c}}\n  \
                   - {address: trust.example.com, trust: CERTIFICATES, allow: [GET /], login: {file: ~/.example/login.json, key: token, expires: a.d, renew: renewer}}\n\
                 env: [C=3, \"D=~/d\"]\n\
                 files: {~/.example/login.json: \"false\", ~/settings: settings}",
        pack: b"env: [B=2, A]\n\
                network:\n  \
                  - {address: trust2.example.com, trust: CERTIFICATES, allow: [GET /], login: {file: ~/.example/login.json, key: token}}\n  \
                  - {address: OPEN.example.com:443, via: OPEN_URL, allow: [GET /a, POST /b]}\n  \
                  - address: login.example.com\n    \
                    via: LOGIN_URL\n    \
                    allow: [GET /]\n    \
                    login: {file: BASE/real/login.json, key: token, header: authorization, adds: {X-A: a.c, X-B: b}}\n  \
                  - {address: trust.example.com, trust: CERTIFICATES, allow: [GET /], login: {file: ~/.example/login.json, key: token, expires: a.d, renew: renewer}}\n  \
                  - {address: login.example.com:8443, via: GONE_URL, allow: [GET /], login: {file: ~/gone/login.json, key: token, expires: b, renew: no-renewer -x}}",
        files: &[
            ("files/false", r#"{"token": "a.b.${false-key}"}"#),
            ("files/settings", "${via:OPEN_URL}/v1 ${via:LOGIN_URL} ${via:OPEN_URL} ${other}"),
        ],
        false_key: Some("FALSE"),
        only_write: Some("project/fix"),
        ..ASKED
    });
    let list = &answer.list;
    assert!(!list.is_null(), "{answer:?}");

    // The entries of `open.` have no login, and are checked on their own below.
    let entries: Vec<String> = list["entries"].as_array().unwrap().iter()
        .filter(|entry| !read(&entry["host"]).starts_with("open."))
        .map(|entry| {
            let optional = |value: &Value| if value.is_null() { "-".to_owned() } else { read(value) };
            let allow: Vec<String> = pairs(&entry["allow"], "method", "path").into_iter()
                .map(|(method, path)| format!("{method} {path}"))
                .collect();
            let words = |words: &Value| if words.is_null() {
                "-".to_owned()
            } else {
                words.as_array().unwrap().iter().map(read).collect::<Vec<_>>().join(" ")
            };
            let login = &entry["login"];
            let adds: Vec<String> = login["adds"].as_array().unwrap().iter()
                .map(|added| format!("{}={}", read(&added["name"]), words(&added["field"])))
                .collect();
            format!(
                "{}:{} {}:{} via {} {} trust {} [{}] {} {} {} [{}] expires {} renew {} {:?}",
                read(&entry["host"]), entry["port"],
                machine.short(&entry["decider"]["file"]), entry["decider"]["line"],
                optional(&entry["variable"]), entry["local_port"], optional(&entry["trust"]), allow.join(", "),
                machine.short(&login["file"]), words(&login["key"]), read(&login["header"]), adds.join(", "),
                words(&login["expires"]), words(&login["renew"]),
                pairs(&login["renew_environment"], "name", "value"),
            )
        })
        .collect();
    let d = machine.filled("BASE/home/d");
    let want = [
        "login.example.com:443 policy:8 via LOGIN_URL 28130 trust - [GET /] real/login.json token Authorization \
         [X-A=a c, X-B=b] expires - renew - []".to_owned(),
        format!("trust.example.com:443 policy:12 via - null trust CERTIFICATES [GET /] real/login.json token Authorization \
                 [] expires a d renew renewer [(\"C\", \"3\"), (\"D\", {d:?})]"),
        "trust2.example.com:443 pack:3 via - null trust CERTIFICATES [GET /] real/login.json token Authorization \
         [] expires - renew - []".to_owned(),
        "login.example.com:8443 pack:10 via GONE_URL 28131 trust - [GET /] home/gone/login.json token Authorization \
         [] expires b renew no-renewer -x [(\"B\", \"2\")]".to_owned(),
    ];
    assert_eq!(entries, want);
    let open = &list["entries"][0];
    assert_eq!((read(&open["host"]), open["local_port"].as_u64()), ("open.example.com".to_owned(), Some(28129)));
    let allowed = [("GET", "/a"), ("POST", "/b")].map(|(method, path)| (method.to_owned(), path.to_owned()));
    assert_eq!(pairs(&open["allow"], "method", "path"), allowed);
    assert!(open["login"].is_null(), "{open}");
    assert_eq!(read(&list["false_key"]), "FALSE");
    assert_eq!(read(&list["home"]), machine.filled("BASE/home"));
    assert!(read(&list["outside_path"]).starts_with("relative::"));

    // --write leaves the project out, and another tent of the same policy can write there all the same.
    assert!(machine.describe(list).contains(&"read project policy:2".to_owned()));
    let widest = serde_json::json!({ "places": list["widest"] });
    assert!(machine.describe(&widest).contains(&"write project policy:2".to_owned()));
    let network: Vec<String> = list["network"].as_array().unwrap().iter().map(|open| read(&open["host"])).collect();
    assert_eq!(network, ["example.com"]);
    let environment = pairs(&list["environment"], "name", "value");
    let last = [
        ("OPEN_URL", "http://127.0.0.1:28129"), ("LOGIN_URL", "http://127.0.0.1:28130"),
        ("CERTIFICATES", "/run/tenter/certificates.pem"), ("GONE_URL", "http://127.0.0.1:28131"),
    ];
    let last = last.map(|(name, value)| (name.to_owned(), value.to_owned()));
    assert_eq!(environment[environment.len() - last.len()..], last);

    let logins: Vec<(String, String, Vec<String>, Vec<String>)> = list["logins"].as_array().unwrap().iter()
        .map(|login| {
            let all = |key: &str| login[key].as_array().unwrap().iter().map(|one| machine.short(one)).collect();
            (machine.short(&login["file"]), read(&login["address"]), all("rules"), all("environment"))
        })
        .collect();
    let written = |file: &str, address: &str, rules: &[&str]| {
        let environment: &[&str] = if file == "policy" { &["C=3", "D=~/d"] } else { &["A", "B=2"] };
        let owned = |texts: &[&str]| texts.iter().map(|&text| text.to_owned()).collect::<Vec<_>>();
        (file.to_owned(), address.to_owned(), owned(rules), owned(environment))
    };
    let file = "file: ~/.example/login.json";
    let want = [
        written("policy", "login.example.com:443", &["via: LOGIN_URL", "allow: GET /", file, "key: token",
            "header: Authorization", "adds: X-A from a.c", "adds: X-B from b"]),
        written("policy", "trust.example.com:443", &["trust: CERTIFICATES", "allow: GET /", file, "key: token",
            "header: Authorization", "expires: a.d", "renew: renewer"]),
        written("pack", "trust2.example.com:443", &["trust: CERTIFICATES", "allow: GET /", file, "key: token",
            "header: Authorization"]),
        written("pack", "login.example.com:443", &["via: LOGIN_URL", "allow: GET /", "file: real/login.json",
            "key: token", "header: Authorization", "adds: X-A from a.c", "adds: X-B from b"]),
        written("pack", "trust.example.com:443", &["trust: CERTIFICATES", "allow: GET /", file, "key: token",
            "header: Authorization", "expires: a.d", "renew: renewer"]),
        written("pack", "login.example.com:8443", &["via: GONE_URL", "allow: GET /", "file: ~/gone/login.json",
            "key: token", "header: Authorization", "expires: b", "renew: no-renewer -x"]),
    ];
    assert_eq!(logins, want);
    assert_eq!(answer.logins, list["logins"]);

    let put_in: Vec<(String, String)> = list["places"].as_array().unwrap().iter()
        .filter(|place| place["kind"] == "put-in")
        .map(|place| (machine.short(&place["path"]), read(&place["content"])))
        .collect();
    let settings = "http://127.0.0.1:28129/v1 http://127.0.0.1:28130 http://127.0.0.1:28129 ${other}";
    let want = [("home/settings", settings), ("real/login.json", r#"{"token": "a.b.FALSE"}"#)];
    assert_eq!(put_in, want.map(|(path, content)| (path.to_owned(), content.to_owned())));
    assert_eq!(answer.files, ["files/false", "files/settings", "packs/default.yaml", "packs/pack.yaml", "policy.yaml"]);

    let warnings: Vec<String> = list["warnings"].as_array().unwrap().iter().map(|one| machine.short(one)).collect();
    let parts = ["the login file home/gone/login.json is missing", "login.example.com is not renewed (pack:10): no-renewer"];
    assert_eq!(warnings.len(), parts.len(), "{warnings:?}");
    for (warning, part) in warnings.iter().zip(parts) {
        assert!(warning.contains(part), "{warning}");
    }
}

#[test]
fn opens_only_its_own_account_for_the_pack_claude() {
    // Each row holds its name, the variable's account, and where the false login and the file about
    // the first start are put in.
    let cases = [
        (
            "without a variable",
            None,
            "home/.claude/.credentials.json",
            "home/.claude.json",
        ),
        (
            "with a variable",
            Some("BASE/accounts/two"),
            "accounts/two/.credentials.json",
            "accounts/two/.claude.json",
        ),
    ];
    for (number, (name, account, login, start)) in cases.into_iter().enumerate() {
        let tree = [
            "bin1/claude",
            "home/.claude/.credentials.json",
            "home/.claude/settings.json",
            "accounts/two/.credentials.json",
            "accounts/two/settings.json",
            "accounts/two/history",
        ];
        let machine = Machine::new(&format!("claude-{number}"), &tree);
        let variables = account.map(|account| [("CLAUDE_CONFIG_DIR", account)]);
        let answer = machine.ask(&Asked {
            policy: "write: [.]",
            packs: "claude",
            variables: variables.as_ref().map_or(&[], |one| one.as_slice()),
            false_key: Some("FALSE"),
            with_uncopied: true,
            ..ASKED
        });
        let list = &answer.list;
        assert!(!list.is_null(), "{name}: {answer:?}");
        let entries = list["entries"].as_array().unwrap();
        assert_eq!(entries.len(), 1, "{name}: {entries:?}");
        assert_eq!(machine.short(&entries[0]["login"]["file"]), login, "{name}");
        assert_eq!(list["warnings"], json!([]), "{name}");

        let places = list["places"].as_array().unwrap();
        let put_in: Vec<(String, Value)> = places
            .iter()
            .filter(|place| place["kind"] == "put-in")
            .map(|place| (machine.short(&place["path"]), read(&place["content"])))
            .filter(|(path, _)| path.ends_with(".json"))
            .map(|(path, content)| (path, serde_json::from_str(&content).unwrap()))
            .collect();
        let file = |wanted: &str| &put_in.iter().find(|(path, _)| path == wanted).unwrap().1;
        assert_eq!(put_in.len(), 3, "{name}: {put_in:?}");
        assert_eq!(
            file(login)["claudeAiOauth"]["accessToken"],
            "FALSE",
            "{name}"
        );
        assert_eq!(file(start)["hasCompletedOnboarding"], true, "{name}");

        let account = login.strip_suffix("/.credentials.json").unwrap();
        let wanted = [
            ("projects/-home-me-S-k-1/a", Some("write")),
            ("projects/-home-me-S-k-1/memory/a", Some("closed-folder")),
            ("settings.json", Some("read")),
            ("projects/other", None),
            ("history", None),
        ];
        for (inside, kind) in wanted {
            let path = machine.filled(&format!("BASE/{account}/{inside}"));
            let decider = places
                .iter()
                .map(|place| (read(&place["path"]), place["kind"].as_str()))
                .filter(|(around, _)| path == *around || path.starts_with(&format!("{around}/")))
                .max_by_key(|(around, _)| around.len());
            assert_eq!(decider.and_then(|(_, kind)| kind), kind, "{name}: {inside}");
        }
    }
}

#[test]
#[rustfmt::skip]
fn refuses_lines_with_file_and_line() {
    const MADE_BY_AGENT: &str = "an agent could have made";
    let user_folder = format!("/run/user/{}", geteuid().as_raw());
    let in_user_folder = format!("read: [{user_folder}]");
    let tenter_in_user_folder = format!("read: [{user_folder}/tenter/x]");
    let utf16: Vec<u8> = [0xff, 0xfe].into_iter()
        .chain("read: [/usr]".encode_utf16().flat_map(u16::to_le_bytes))
        .collect();
    const OPENS_LOGIN: &str = "with it the login file";
    const REAL_LOGIN: &str = "home/.example/login.json";
    const EXAMPLE_LOGIN: &str = "~/.example/login.json";
    // Returns the line, and one below it for an address whose login lies in the file.
    let with_login = |line: &str, file: &str| -> &'static str {
        format!("{line}\nnetwork: [{{address: api.example.com, via: API_URL, allow: [GET /], login: {{file: {file}, key: token}}}}]").leak()
    };
    let asked = |policy| Asked { policy, ..ASKED };
    let packed = |policy, pack: &'static str| Asked { policy, pack: pack.as_bytes(), ..ASKED };
    let narrowed = |policy, only_write| Asked { policy, only_write: Some(only_write), ..ASKED };
    let owned = |policy, own| Asked { policy, own: Some(own), ..ASKED };
    let deep_file = format!("project/shut/{}s", "in/".repeat(200));
    let deep_name = format!("cache/s = {deep_file}");
    let deep_folder = format!("project/shut/a/{}", "in/".repeat(200));
    // Each row holds its name, what the tree has beside what every machine here has, what is asked,
    // the file and the line that are refused, and a part of the reason. A line of 0 stands for no line.
    type Row<'a> = (&'a str, &'a [&'a str], Asked<'a>, &'a str, u64, &'a str);
    let cases: &[Row] = &[
        ("file under sockets", &[], asked("sockets: [~/open/file]"), "policy", 2, "sockets takes the folder"),
        ("own program", &[], owned("write: [., BASE/bin1]", "bin1/bwrap"), "policy", 2, "bwrap"),
        ("own program for the limit on memory", &[],
            Asked { systemd_run: Some("bin1/bwrap"), ..asked("write: [., BASE/bin1]\nmemory: 8G") }, "policy", 2, "bwrap"),
        ("way out of the limit on memory", &[], asked("write: [., /sys/fs/cgroup]\nmemory: 8G"), "policy", 2,
            "could then leave the group"),
        ("way out of the limit on memory in the folder around", &[], asked("write: [., /sys]\nmemory: 8G"), "policy", 2,
            "could then leave the group"),
        ("own program left out by --write", &[],
            Asked { own: Some("bin1/bwrap"), ..narrowed("write: [., BASE/bin1]", "project") }, "policy", 2, "bwrap"),
        ("own program behind a link", &[], owned("write: [., BASE/bin2]", "bin2/bwrap"), "policy", 2, "bwrap"),
        ("own program in a cache", &[], Asked { own: Some("bin1/bwrap"), ..packed("", "env: [A=2]\ncache: [BASE/bin1]") },
            "pack", 2, "bwrap"),
        ("folder of git", &["bin1/git"], owned("write: [BASE/bin1]", "bin1/git"), "policy", 2, "bin1/git"),
        ("folder in _tenter", &[], asked("write:\n  - .\n  - ./_tenter/packs"), "policy", 4, "_tenter"),
        ("folder in _tenter through a link", &[], asked("write: [./linked]"), "policy", 2, "_tenter"),
        ("file in .tenter", &[], asked("read: [./.tenter/log]"), "policy", 2, ".tenter"),
        ("write through a dead link", &[], asked("write: [./dead]"), "policy", 2, "cannot be looked up"),
        ("--write outside the policy", &[], narrowed("write: [.]", "home"), "", 0, "--write"),
        ("--write in a locked folder", &[], narrowed("write: [.]", "project/.git"), "", 0, "--write"),
        ("protected name is a link", &["project/.vscode -> real"], asked("write: [.]"), "policy", 2,
            ".vscode is a link, and tenter cannot lock or close a name that an agent can replace: put what it leads to in its place"),
        ("_tenter is a link", &["cache/_tenter -> x"], packed("", "env: [A=2]\nwrite: [BASE/cache]"), "pack", 2,
            "_tenter is a link"),
        (".tenter is a link", &["cache/.tenter -> x"], packed("", "env: [A=2]\nwrite: [BASE/cache]"), "pack", 2,
            ".tenter is a link"),
        ("link in a folder that cannot be searched", &["project/d/z.pem -> x"],
            Asked { unsearchable: Some("project/d"), ..asked("write: [.]\nexclude: ['*.pem']") },
            "policy", 3, "project/d/z.pem: Permission denied (os error 13): the folder project/d cannot be entered"),
        ("one of two paths in a folder that cannot be searched", &["project/d/named"],
            Asked { unsearchable: Some("project/d"), ..asked("write: [.]\nexclude: [.env, ./d/named]") },
            "policy", 3, "project/d/named: Permission denied (os error 13): the folder project/d cannot be entered"),
        ("one of two links into a folder that cannot be searched",
            &["project/d/named", "project/two/", "project/one -> d/named"],
            Asked { unsearchable: Some("project/d"), ..asked("read: [./two, ./one]") },
            "policy", 2, "project/one, which leads to"),
        ("folder that cannot be looked at", &["project/d/e/"],
            Asked { unsearchable: Some("project/d"), ..asked("write: [.]") }, "policy", 2,
            "project/d/e: Permission denied (os error 13): the folder project/d cannot be entered: \
             give the right back with chmod u+x project/d"),
        ("open folder that cannot be read", &["project/shut/"],
            Asked { unreadable: Some("project/shut"), ..asked("write: [.]") }, "policy", 2,
            "names to lock and close: project/shut: Permission denied (os error 13): the folder project/shut cannot be read: \
             give the right back with chmod u+rx project/shut, or move the folder out of what the policy opens"),
        ("closed folder that cannot be read", &["project/shut/"],
            Asked { unreadable: Some("project/shut"), ..asked("write: [.]\nexclude: [./shut]") }, "policy", 3,
            "has a second name that is open: project/shut: Permission denied (os error 13): \
             the folder project/shut cannot be read: give the right back with chmod u+rx project/shut, or move"),
        ("closed file that cannot be looked at", &["project/d/.env"],
            Asked { unsearchable: Some("project/d"), ..asked("write: [.]\nexclude: [.env]") }, "", 0,
            "look at what it is to close: project/d/.env: Permission denied (os error 13): the folder project/d cannot"),
        (".git that cannot be looked at", &["project/d/.git/"],
            Asked { unsearchable: Some("project/d"), ..asked("write: [.]") }, "policy", 2,
            "project/d/.git: Permission denied (os error 13): the folder project/d cannot be entered"),
        ("closed folder that cannot be searched", &["project/d/e"],
            Asked { unsearchable: Some("project/d"), ..asked("write: [.]\nexclude: [./d]") }, "policy", 3,
            "project/d/e: Permission denied (os error 13): the folder project/d cannot be entered"),
        ("folder that cannot be searched, with a name that a shell would run", &["project/a'; b/e/"],
            Asked { unsearchable: Some("project/a'; b"), ..asked("write: [.]") }, "policy", 2,
            r#"chmod u+x 'project/a'"'"'; b'"#),
        ("closed file open by another name", &["project/.env", "project/copy = project/.env"],
            asked("write: [.]\nexclude: [.env]"), "policy", 3, "project/copy"),
        ("closed file open in .git", &["project/.env", "project/.git/copy = project/.env"],
            asked("read: [.]\nexclude: [.env]"), "policy", 3, ".git/copy"),
        ("file in a closed folder open by another name", &["project/shut/in/s", "cache/s = project/shut/in/s"],
            packed("write: [.]\nexclude: [./shut]", "env: [A=2]\nread: [BASE/cache]"), "policy", 3, "cache/s"),
        // All that is open is seen long before the file in the closed folder is.
        ("file deep in a closed folder open by another name", &[&deep_file, &deep_name],
            packed("write: [.]\nexclude: [./shut]", "env: [A=2]\nread: [BASE/cache]"), "policy", 3, "cache/s"),
        // The closed name lies right in a folder that holds an open one, and is reached last.
        ("file in a closed folder open by a name deeper in it",
            &[&deep_folder, "project/shut/open/s", "project/shut/s = project/shut/open/s"],
            asked("write: [.]\nexclude: [./shut]\nread: [./shut/open]"), "policy", 3, "project/shut/open/s"),
        ("folder in a closed one that cannot be read, when an open file has a name that is not open",
            &["project/shut/in/s", "cache/s = project/shut/in/s"],
            Asked { unreadable: Some("project/shut/in"),
                ..packed("write: [.]\nexclude: [./shut]", "env: [A=2]\nread: [BASE/cache]") },
            "policy", 3, "has a second name that is open: project/shut/in: Permission denied"),
        ("locked file open by another name", &["project/.git/config", "project/copy = project/.git/config"],
            asked("write: [.]"), "policy", 2, "project/copy"),
        ("file for reading that another name lets an agent change", &["kept/a", "project/a = kept/a"],
            asked("write: [.]\nread: [BASE/kept]"), "policy", 2,
            "kept/a is open only for reading, but the same file can be changed as project/a"),
        ("file for reading by --write that another name lets an agent change",
            &["project/seen/a", "project/fix/b = project/seen/a"],
            narrowed("write: [.]", "project/fix"), "policy", 2, "can be changed as project/fix/b"),
        ("file with a name in a store that a line under read names itself",
            &["store/a", "kept/lib/a = store/a", "project/lib/a = store/a"],
            asked("write: [.]\nread: [BASE/kept/lib/a]"), "policy", 2, "can be changed as project/lib/a"),
        ("closed file under a file put in open by another name",
            &["project/login.json", "project/copy = project/login.json"],
            asked("write: [.]\nexclude: [login.json]\nfiles: {./login.json: a}"), "policy", 3, "project/copy"),
        ("locked file under a file put in open by another name",
            &["project/.mcp.json", "project/copy = project/.mcp.json"],
            asked("write: [.]\nfiles: {./.mcp.json: a}"), "policy", 2, "project/copy"),
        ("file in a closed folder that only looks like git's objects",
            &["project/HEAD", "project/refs/", "project/objects/s", "project/copy = project/objects/s"],
            asked("write: [.]\nexclude: [./objects]"), "policy", 3, "project/copy"),
        ("file in _tenter open by another name",
            &["camp/_tenter/files/a", "cache/policy = camp/_tenter/files/a"],
            packed("read: [.]", "env: [A=2]\ncache: [BASE/cache]"), "pack", 2, "cache/policy"),
        ("--write that is missing", &[], narrowed("write: [.]", "project/gone"), "", 0, "does not exist"),
        ("link under write", &[], asked("write: [., ./way]"), "policy", 2, MADE_BY_AGENT),
        ("link under read", &[], asked("write: [.]\nread: [./way/in]"), "policy", 3, MADE_BY_AGENT),
        ("link that a * matches", &[], asked("write: [.]\nread: ['./w*']"), "policy", 3, MADE_BY_AGENT),
        ("link under scripts", &[], asked("write: [.]\nscripts: [./way]"), "policy", 3, MADE_BY_AGENT),
        ("link in a folder that --write leaves out", &[],
            narrowed("write: [.]\nread: [./way]", "project/real"), "policy", 3, MADE_BY_AGENT),
        ("protected name by its full path", &[],
            asked("read: [.]\nwrite: [BASE/project/.idea/x]"), "policy", 3, ".idea"),
        ("protected name through a link", &["home/tasks -> ../project/.idea"],
            asked("read: [.]\nwrite: [~/tasks]"), "policy", 3, ".idea"),
        ("* in a protected name by its full path", &[],
            asked("read: [.]\nwrite: ['BASE/project/.idea/*']"), "policy", 3, "leads to .idea"),
        ("* in a protected name in the home folder", &["home/open/.vscode/x"],
            asked("read: [~/open]\nwrite: ['~/open/.vscode/*']"), "policy", 3, "leads to .vscode"),
        ("* that matches nothing in a missing protected name", &[],
            asked("read: [.]\nwrite: ['BASE/project/.husky/*']"), "policy", 3, "leads to .husky"),
        ("* in a protected name through a link", &["home/tasks -> ../project/.idea"],
            asked("read: [.]\nwrite: ['~/tasks/*']"), "policy", 3, "leads to .idea"),
        (".git through a link", &["home/hooks -> ../project/.git"], asked("write: [~/hooks]"), "policy", 2, ".git"),
        ("cache in a .git through a link", &["home/hooks -> ../project/.git"],
            packed("", "env: [A=2]\ncache: [~/hooks]"), "pack", 2, "lies in a .git"),
        ("folder in the place of a lock file", &["home/lock/"],
            packed("", "cache: [~/fetched]\nlock-files: [~/lock]"), "pack", 2, "home/lock is no ordinary file"),
        ("link in the place of a lock file", &["home/lock -> elsewhere"],
            packed("", "cache: [~/fetched]\nlock-files: [~/lock]"), "pack", 2, "home/lock is no ordinary file"),
        ("lock file where another line makes a folder", &[],
            packed("write: [~/lock/in]", "cache: [~/fetched]\nlock-files: [~/lock]"), "pack", 2, "makes a folder at"),
        ("lock file where a line under exclude makes a folder", &[],
            packed("write: [.]\nexclude: [./lock/]", "cache: [BASE/project/fetched]\nlock-files: [BASE/project/lock]"),
            "pack", 2, "makes a folder at"),
        ("* that matches nothing in .git through a link", &["home/hooks -> ../project/.git"],
            asked("write: ['~/hooks/*']"), "policy", 2, "lies in a .git"),
        ("refused /", &[], asked("read: [/]"), "policy", 2, "no line can name it"),
        ("refused /etc", &[], asked("write: [/etc]"), "policy", 2, "no line can name it"),
        ("refused /etc/group", &[], asked("read: [/etc/group]"), "policy", 2, "no line can name it"),
        ("refused /etc/hosts", &[], asked("read: [/etc/hosts]"), "policy", 2, "no line can name it"),
        ("refused /etc/gitconfig", &[], asked("read: [/etc/gitconfig]"), "policy", 2, "no line can name it"),
        ("refused /etc/tenter", &[], asked("read: [/etc/tenter]"), "policy", 2, "no line can name it"),
        ("refused /run", &[], asked("scripts: [/run]"), "policy", 2, "no line can name it"),
        ("refused /run/user", &[], asked("read: [/run/user]"), "policy", 2, "no line can name it"),
        ("refused user folder", &[], asked(&in_user_folder), "policy", 2, "no line can name it"),
        ("refused tenter in the user folder", &[], asked(&tenter_in_user_folder), "policy", 2, "no line can name it"),
        ("refused folder of the camp", &[], asked("read: [BASE/run/tenter/x]"), "policy", 2, "no line can name it"),
        ("refused in /run/tenter", &[], asked("read: [/run/tenter/x]"), "policy", 2, "no line can name it"),
        ("refused in /proc", &[], asked("read: [/proc/version]"), "policy", 2, "no line can name it"),
        ("refused /dev in a pack", &[], packed("read: [.]", "env: [A=2]\nwrite: [/dev]"), "pack", 2,
            "no line can name it"),
        ("refused /tmp under exclude", &[], asked("exclude: [/tmp]"), "policy", 2, "no line can name it"),
        ("refused by a *", &[], asked("read: ['/e*c']"), "policy", 2, "no line can name it"),
        ("refused through a link", &["home/out -> /tmp"], asked("read: [~/out]"), "policy", 2, "no line can name it"),
        // The policy and the packs cannot be read.
        ("pack that is not there", &[], Asked { packs: "pack, gone", ..asked("read: [.]") }, "policy", 3,
            "is not shipped"),
        ("U+2028 before a line of a pack", &[], packed("read: [.]", "env: [A=2]\n# x\u{2028}exclude: [./a]"),
            "pack", 2, "U+2028"),
        ("pack in UTF-16", &[], Asked { pack: &utf16, ..asked("read: [.]") }, "pack", 1, "UTF-8"),
        // The programs, the variables, the addresses, the logins and the files that are put in.
        ("program of renew", &[], asked(with_login("write: [BASE/bin1]", "~/a, expires: b, renew: bwrap")),
            "policy", 2, "to renew a login"),
        ("program of renew by its full path", &[],
            asked(with_login("write: [BASE/bin1]", "~/a, expires: b, renew: BASE/bin1/bwrap")),
            "policy", 2, "to renew a login"),
        ("program of renew left out by --write", &[],
            narrowed(with_login("write: [., BASE/bin1]", "~/a, expires: b, renew: bwrap"), "project"),
            "policy", 2, "to renew a login"),
        ("program of renew behind a link", &[],
            asked(with_login("write: [BASE/bin2]", "~/a, expires: b, renew: bwrap")), "policy", 2, "to renew a login"),
        ("two values in two packs", &[],
            Asked { packs: "other, pack", ..packed("read: [.]", "commands: []\nenv: [A=2]") }, "pack", 2,
            "line 1 of camp/_tenter/packs/other.yaml"),
        ("two commands for outside", &[], packed("outside: {a: b}", "read: [/usr]\noutside: {a: b}"), "pack", 2,
            "listed twice"),
        ("link under commands", &[], asked("write: [BASE/bin2]\ncommands: [bwrap]"), "policy", 3, MADE_BY_AGENT),
        ("link under files", &[], asked("write: [.]\nfiles: {./way/file: a}"), "policy", 3, MADE_BY_AGENT),
        ("refused under files", &[], asked("files: {/etc/passwd: a}"), "policy", 2, "no line can name it"),
        ("file put in _tenter", &[], asked("files: {./_tenter/x: a}"), "policy", 2, "_tenter"),
        ("file put in a .tenter", &[], asked("files: {./.tenter/log: a}"), "policy", 2, ".tenter"),
        ("file put in an open folder without one", &[], asked("write: [.]\nfiles: {./real/new: a}"),
            "policy", 3, "there is no file"),
        ("file put in the place of a folder", &[], asked("write: [.]\nfiles: {./real: a}"),
            "policy", 3, "not an ordinary file"),
        ("file put in that is not there", &[], asked("files: {~/new: gone}"), "policy", 2, "cannot be read"),
        ("two files for one place", &[], packed("files: {~/new: a}", "env: [A=2]\nfiles: {~/new: b}"),
            "pack", 2, "another file"),
        ("link under an equal second files line", &[],
            asked("write: [.]\nfiles: {BASE/home/open/file: a, ./way/file: a}"), "policy", 3, MADE_BY_AGENT),
        ("file put in inside another", &[], asked("files: {~/new: a, ~/new/b: a}"), "policy", 2, "puts a file in as"),
        ("file put in where a folder is made", &[], asked("write: [~/made]\nfiles: {~/made: a}"),
            "policy", 3, "makes a folder"),
        ("line that opens a login file", &[REAL_LOGIN],
            asked(with_login("read: [~/.example/login.json]", EXAMPLE_LOGIN)), "policy", 2, OPENS_LOGIN),
        ("line that opens a folder above a login file", &[REAL_LOGIN],
            asked(with_login("write: [~/]", EXAMPLE_LOGIN)), "policy", 2, OPENS_LOGIN),
        ("line above a login file that is closed again", &[REAL_LOGIN],
            asked(with_login("read: [~/.example]\nexclude: [~/.example/login.json]", EXAMPLE_LOGIN)),
            "policy", 2, OPENS_LOGIN),
        ("line with a * for a login file in a closed folder", &[REAL_LOGIN],
            asked(with_login("read: ['~/.example/*']\nexclude: [~/.example]", EXAMPLE_LOGIN)),
            "policy", 2, OPENS_LOGIN),
        ("line above a login file that --write leaves out", &["project/login.json"],
            narrowed(with_login("write: [.]", "./login.json"), "project/real"), "policy", 2, OPENS_LOGIN),
        ("scripts beside a login file", &[REAL_LOGIN], asked(with_login("scripts: [~/.example]", EXAMPLE_LOGIN)),
            "policy", 2, OPENS_LOGIN),
        ("program that is a login file", &["bin1/login"], asked(with_login("commands: [login]", "BASE/bin1/login")),
            "policy", 2, OPENS_LOGIN),
        ("pack above a login file behind a link", &["real/login.json", "home/.example -> ../real"],
            packed(with_login("", EXAMPLE_LOGIN), "env: [A=2]\nread: [BASE/real]"), "pack", 2, OPENS_LOGIN),
        ("missing login file below an opened folder", &["home/.example/"],
            asked(with_login("read: [~/.example]", EXAMPLE_LOGIN)), "policy", 2, OPENS_LOGIN),
        ("scripts for the missing folder of a login file", &[],
            asked(with_login("scripts: [~/.example]", EXAMPLE_LOGIN)), "policy", 2, OPENS_LOGIN),
        ("line with a * for a missing login file", &["home/.example/"],
            asked(with_login("read: ['~/.example/*']", EXAMPLE_LOGIN)), "policy", 2, OPENS_LOGIN),
        ("line for a missing login file", &[], asked(with_login("read: [~/.example/login.json]", EXAMPLE_LOGIN)),
            "policy", 2, OPENS_LOGIN),
        ("login file in _tenter", &[], asked(with_login("", "BASE/camp/_tenter/login.json")),
            "policy", 3, "which tenter opens"),
        ("login file put in as it is", &[REAL_LOGIN, "camp/_tenter/files/login -> ../../../home/.example/login.json"],
            asked(with_login("files: {~/copy: login}", EXAMPLE_LOGIN)), "policy", 2, "it is the login file"),
        ("login file with a second name", &[REAL_LOGIN, "copy = home/.example/login.json"],
            asked(with_login("", EXAMPLE_LOGIN)), "policy", 3, "second name"),
        ("login file that is a link", &["real/login.json", "home/.example/login.json -> ../../real/login.json"],
            asked(with_login("", EXAMPLE_LOGIN)), "policy", 3, "is a link"),
        ("login file that is a folder", &["home/.example/login.json/"],
            asked(with_login("", EXAMPLE_LOGIN)), "policy", 3, "not an ordinary file"),
        ("login file behind a link that an agent can replace", &[],
            asked(with_login("write: [.]", "./way/login.json")), "policy", 3, MADE_BY_AGENT),
        ("two sets of rules for one address", &[], packed(with_login("", "~/a"),
            "env: [A=2]\nnetwork: [{address: api.example.com, via: API_URL, allow: [GET /]}]"),
            "pack", 2, "other rules"),
        ("line without rules beside an address with them", &[], packed(with_login("", "~/a"),
            "env: [A=2]\nnetwork: [api.example.com]"), "pack", 2, "has rules"),
        ("two addresses for one variable", &[], packed(with_login("", "~/a"),
            "env: [A=2]\nnetwork: [{address: other.example.com, via: API_URL, allow: [GET /]}]"),
            "pack", 2, "is set for api.example.com already"),
        ("one variable under via and trust", &[], packed(with_login("", "~/a"),
            "env: [A=2]\nnetwork: [{address: other.example.com, trust: API_URL, allow: [GET /], login: {file: ~/a, key: b}}]"),
            "pack", 2, "is set for api.example.com already"),
        ("variable of an address under env", &[], asked(with_login("env: [API_URL]", "~/a")),
            "policy", 2, "API_URL gets"),
        ("variable under trust and env", &[], packed("env: [FILE=/a]",
            "env: [A=2]\nnetwork: [{address: other.example.com, trust: FILE, allow: [GET /], login: {file: ~/a, key: b}}]"),
            "policy", 2, "FILE gets"),
        ("false key without a login", &[], asked("files: {~/new: key}"),
            "policy", 2, "no address in this tent has a login"),
        ("address of an unknown variable", &[], asked(with_login("files: {~/new: url}", "~/a")),
            "policy", 2, "${via:GONE_URL}"),
    ];
    let files = [
        ("files/a", ""), ("files/key", "${false-key}"), ("files/url", "${via:GONE_URL}"), ("packs/pack/b", "b"),
        ("packs/other.yaml", "env: [A=1]"),
    ];
    let always = [
        "bin1/bwrap", "bin2/bwrap -> ../bin1/bwrap", "project/_tenter/packs/", "project/linked -> _tenter",
        "project/.tenter/log", "project/.git/", "project/dead -> gone/../real", "project/real/",
        "project/way -> ../home/open", "home/open/in/", "home/open/file", "project/.idea/x",
    ];
    for (number, &(name, tree, asked, file, line, reason)) in cases.iter().enumerate() {
        let machine = Machine::new(&format!("refused-{number}"), &[&always[..], tree].concat());
        let answer = machine.ask(&Asked { files: &files, ..asked });
        // What cannot be read stands beside what was read, and not in it.
        let unread = ["pack that is not there", "U+2028 before a line of a pack", "pack in UTF-16"].contains(&name);
        let refused = if unread { &answer.unread } else { &answer.refused };
        assert!(!refused.is_null(), "{name}: {answer:?}");
        let said = machine.short(refused);
        assert!(said.contains(reason), "{name}: {said}");
        if line == 0 {
            assert!(!said.starts_with("policy") && !said.starts_with("pack"), "{name}: {said}");
        } else {
            assert!(said.starts_with(&format!("{file}:{line}: ")), "{name}: {said}");
        }
    }
}

/// Holds the folder of the machine in a run of this test program that sees a mount of it.
const MOUNTED_BASE: &str = "TENTER_TEST_MOUNTED_BASE";

#[test]
fn looks_through_closed_folders_when_a_mount_shows_a_file_twice() {
    const NAME: &str = "looks_through_closed_folders_when_a_mount_shows_a_file_twice";
    // Each row holds its name, what the tree has, the file or folder that is mounted and where,
    // what is asked, and a part of the refusal when there is one.
    type Row<'a> = (
        &'a str,
        &'a [&'a str],
        [&'a str; 2],
        Asked<'a>,
        Option<&'a str>,
    );
    let deep_folder = format!("project/shut/a/{}", "in/".repeat(200));
    let cases: &[Row] = &[
        (
            "closed-folder",
            &[
                &deep_folder,
                "project/shut/s",
                "project/shut/x",
                "cache/s = project/shut/s",
                "mirror/",
            ],
            ["project/shut", "mirror"],
            Asked {
                policy: "write: [.]\nexclude: [./shut]",
                pack: b"env: [A=2]\nread: [BASE/cache, BASE/mirror/x]",
                ..ASKED
            },
            Some("can be read as cache/s"),
        ),
        // Every name of each open file is open, and a mount over the very path it shows is no second path,
        // so the folder that cannot be read is not reached.
        (
            "over-itself",
            &["project/shut/in/s", "project/a", "project/b = project/a"],
            ["project", "project"],
            Asked {
                policy: "write: [.]\nexclude: [./shut]",
                unreadable: Some("project/shut/in"),
                ..ASKED
            },
            None,
        ),
        // The mounted file counts as a name of the locked one, and `zcache` is gone through before `project`.
        (
            "locked-file",
            &[
                "project/.git/config",
                "project/shut/x/",
                "zcache/r = project/.git/config",
                "zcache/m",
                "project/zz = project/.git/config",
            ],
            ["project/.git/config", "zcache/m"],
            Asked {
                policy: "write: [.]\nexclude: [./shut]",
                pack: b"env: [A=2]\nread: [BASE/zcache]",
                ..ASKED
            },
            Some("can be changed as project/zz"),
        ),
        // The mounted file counts as the second of the two names.
        (
            "read-only-file",
            &["kept/a", "project/x = kept/a", "project/m"],
            ["project/x", "project/m"],
            Asked {
                policy: "write: [.]\nread: [BASE/kept]",
                ..ASKED
            },
            Some("kept/a is open only for reading"),
        ),
    ];
    if let Some(base) = env::var_os(MOUNTED_BASE) {
        // The folder belongs to the run outside, which removes it.
        let machine = ManuallyDrop::new(Machine { base: base.into() });
        let mut rows = cases.iter();
        let row = rows.find(|row| machine.base.to_str().unwrap().contains(row.0));
        let &(name, _, _, asked, part) = row.unwrap();
        let answer = machine.ask(&asked);
        match part {
            Some(part) => {
                let said = machine.short(&answer.refused);
                assert!(said.contains(part), "{name}: {said}");
            }
            None => {
                assert!(!answer.list.is_null(), "{name}: {answer:?}");
                let places = [
                    "locked camp/_tenter",
                    "write project policy:2",
                    "closed-folder project/shut policy:3",
                ];
                assert_eq!(machine.describe(&answer.list), places, "{name}");
                assert_eq!(answer.list["warnings"], json!([]), "{name}");
            }
        }
        return;
    }
    for &(name, tree, [from, onto], ..) in cases {
        let machine = Machine::new(name, tree);
        let program = env::current_exe().unwrap();
        // The run sees no more of this machine than it needs, so that no mount of the machine counts.
        let ended = Command::new("bwrap")
            .args(["--ro-bind", "/usr", "/usr", "--symlink", "usr/lib", "/lib"])
            .args([
                "--symlink",
                "usr/lib64",
                "/lib64",
                "--proc",
                "/proc",
                "--dev",
                "/dev",
            ])
            .arg("--ro-bind")
            .args([&program, &program])
            .arg("--bind")
            .args([&machine.base, &machine.base])
            .arg("--bind")
            .args([machine.base.join(from), machine.base.join(onto)])
            .arg(&program)
            .args(["--exact", NAME])
            .env(MOUNTED_BASE, &machine.base)
            .output()
            .expect("bwrap can be started");
        let said = String::from_utf8_lossy(&ended.stdout);
        assert!(
            ended.status.success() && said.contains("1 passed"),
            "{name}: {ended:?}"
        );
    }
}

#[test]
#[rustfmt::skip]
fn opens_the_worktree_that_the_tent_is_started_in() {
    const OWN: &str = "write: ['${worktree}']\nread: [.]";
    let tree = [
        "project/main/deep/er/", "project/main/shut/", "project/plain/deep/", "far/docs/", "elsewhere/",
    ];
    let machine = Machine::new("own-worktree", &tree);
    let at = |path: &str| machine.base.join(path);
    git(&at("project/main"), &["init", "-q"]);
    git(&at("project/main"), &["commit", "-q", "--allow-empty", "-m", "first"]);
    git(&at("project/main"), &["worktree", "add", "-q", "../tree"]);
    let asked = |start, policy| Asked { policy, start: Some(start), ..ASKED };
    // Returns the places that a line of the policy decides.
    let opened = |start, policy| -> Vec<String> {
        let answer = machine.ask(&asked(start, policy));
        assert!(!answer.list.is_null(), "{start}, {policy}: {answer:?}");
        let places = machine.describe(&answer.list).into_iter();
        places.filter(|place| place.contains(" policy:")).collect()
    };

    let all_read = "read project policy:3";
    let cases: &[(&str, &str, &str, &[&str])] = &[
        ("deep in a repository", "project/main/deep/er", OWN, &[all_read, "write project/main policy:2"]),
        ("worktree", "project/tree", OWN, &[all_read, "write project/tree policy:2"]),
        ("outside git", "project/plain/deep", OWN, &[all_read, "write project/plain/deep policy:2"]),
        ("top of the project, outside git", "project", OWN, &["write project policy:2"]),
        ("outside the project", "elsewhere", OWN, &["write project policy:2"]),
        ("more behind it, and under the other keys", "project/main",
            "write: ['${worktree}']\nread: [., '${worktree}/deep']\nexclude: ['${worktree}/shut']",
            &[all_read, "write project/main policy:2", "read project/main/deep policy:3",
                "closed-folder project/main/shut policy:4"]),
        ("folder that another line holds to reading", "project/main",
            "write: ['${worktree}']\nread: [., ./main]", &[all_read]),
    ];
    for (name, start, policy, want) in cases {
        assert_eq!(opened(start, policy), *want, "{name}");
    }

    // An agent in the other worktree can make a link there, and replace a program.
    symlink("../../far", at("project/tree/way")).unwrap();
    let through_link = "write: ['${worktree}']\nread: [., ./tree/way/docs]";
    let refused = machine.ask(&asked("project/main", through_link)).refused;
    assert!(!refused.is_null());
    let said = machine.short(&refused);
    assert!(said.starts_with("policy:3: ") && said.contains("project/tree/way, which an agent could have made"), "{said}");
    let places = opened("project/main", "write: [./main]\nread: [., ./tree/way/docs]");
    assert!(places.contains(&"read far/docs policy:3".to_owned()), "{places:?}");
    fs::write(at("project/tree/bwrap"), "").unwrap();
    for (policy, is_refused) in [(OWN, true), ("write: [./main]\nread: [.]", false)] {
        let answer = machine.ask(&Asked { own: Some("project/tree/bwrap"), ..asked("project/main", policy) });
        assert_eq!(answer.list.is_null(), is_refused, "{policy}: {answer:?}");
    }

    git(&machine.base, &["init", "-q"]);
    assert_eq!(opened("project/plain/deep", OWN), ["write project policy:2"], "top above the project");
}

#[test]
#[rustfmt::skip]
fn locks_or_opens_the_repositories_of_worktrees() {
    let tree = [
        "project/main/", "project/false/", "project/made/", "far/main/", "project/fake/HEAD", "project/fake/objects/",
        "project/fake/refs/", "project/fake/.env", "project/fake/worktrees/w/", "project/apart/",
    ];
    let machine = Machine::new("worktrees", &tree);
    let at = |path: &str| machine.base.join(path);
    let full = |path: &str| machine.filled(&format!("BASE/{path}"));
    for folder in ["project/main", "far/main"] {
        git(&at(folder), &["init", "-q"]);
        git(&at(folder), &["commit", "-q", "--allow-empty", "-m", "first"]);
    }
    git(&at("project/main"), &["submodule", "--quiet", "add", &full("far/main"), "lib"]);
    git(&at("project/main"), &["worktree", "add", "-q", &full("project/tree")]);
    // The object files of the clone are second names of those in main.
    git(&at("project"), &["clone", "-q", "--bare", "main", "shop.git"]);
    git(&at("project/shop.git"), &["worktree", "add", "-q", &full("project/shop.git/inner"), "-b", "inner"]);
    git(&at("far/main"), &["worktree", "add", "-q", &full("project/far")]);
    git(&at("far"), &["clone", "-q", "--bare", "main", "bare"]);
    git(&at("far/bare"), &["worktree", "add", "-q", &full("project/near"), "-b", "near"]);
    git(&at("far/bare"), &["worktree", "add", "-q", &full("far/bare/other"), "-b", "other"]);
    git(&at("project/apart"), &["init", "-q", "--separate-git-dir", &full("project/store")]);
    // Git also uses a git folder whose objects lie behind a link.
    fs::rename(at("project/store/objects"), at("project/objects-of-store")).unwrap();
    symlink("../objects-of-store", at("project/store/objects")).unwrap();
    // A worktree that was moved by hand still uses its repository, but the record there names the old place.
    git(&at("project"), &["clone", "-q", "--bare", "main", "old.git"]);
    git(&at("project/old.git"), &["worktree", "add", "-q", &full("project/was")]);
    fs::rename(at("project/was"), at("project/moved")).unwrap();
    let written = [
        ("project/false/.git", "gitdir: BASE/far/main/.git/worktrees/far\n"),
        ("project/made/.git", "gitdir: ../fake/worktrees/w\n"),
        ("project/fake/worktrees/w/commondir", "../..\n"),
        ("project/fake/worktrees/w/gitdir", "BASE/project/made/.git\n"),
        ("project/shop.git/x.pem", ""),
    ];
    for (name, content) in written {
        fs::write(at(name), machine.filled(content)).unwrap();
    }
    let files = [("files/start.json", r#"{"${repository}": 1}"#), ("packs/git.yaml", "commands: []")];
    let asked = |policy, packs| Asked { policy, packs, files: &files, ..ASKED };
    let list_of = |asked: Asked| {
        let answer = machine.ask(&asked);
        assert!(!answer.list.is_null(), "{}: {answer:?}", asked.policy);
        answer.list
    };
    let refusal_of = |asked: Asked| {
        let answer = machine.ask(&asked);
        assert!(!answer.refused.is_null(), "{}: {answer:?}", asked.policy);
        machine.short(&answer.refused)
    };

    // The protected folders that are missing are not held, since the policy opens their names.
    let policy = "write: [., ./shop.git/inner, .claude, .codex, .vscode, .idea, .husky, .githooks]\n\
                  exclude: [.env, '*.pem']\nfiles: {~/start.json: start.json}";
    let started = |packs| Asked { start: Some("project/tree"), ..asked(policy, packs) };
    let without_pack = list_of(started("pack"));
    let places = machine.describe(&without_pack);
    assert!(!places.iter().any(|place| place.contains(" far/")), "{places:?}");
    let notes_of = |list: &Value| -> Vec<String> {
        list["notes"].as_array().unwrap().iter().map(|note| machine.short(note)).collect()
    };
    let notes = notes_of(&without_pack);
    assert_eq!(notes.len(), 2, "{notes:?}");
    assert!(notes[0].starts_with("project/apart/.git leads to the git folder project/store,"), "{notes:?}");
    assert!(notes[1].starts_with("project/moved/.git leads to the git folder project/old.git,"), "{notes:?}");

    let list = list_of(started("git"));
    let want = [
        "locked camp/_tenter", "read far/bare", "closed-folder far/bare/other", "read far/main/.git",
        "put-in home/start.json policy:4", "write project policy:2", "locked project/apart/.git", "locked project/fake",
        "closed-file project/fake/.env policy:3", "locked project/false/.git", "locked project/far/.git",
        "locked project/made/.git", "locked project/main/.git", "locked project/main/lib/.git",
        "locked project/moved/.git", "locked project/near/.git", "locked project/old.git",
        "locked project/shop.git", "write project/shop.git/inner policy:2",
        "locked project/shop.git/inner/.git", "closed-file project/shop.git/x.pem policy:3", "locked project/store",
        "locked project/tree/.git",
    ];
    assert_eq!(machine.describe(&list), want);
    let repositories: Vec<String> = list["repositories"].as_array().unwrap().iter()
        .map(|found| {
            let folder = if found["folder"].is_null() { String::new() } else { machine.short(&found["folder"]) };
            format!("{folder} {} {}", machine.short(&found["git_folder"]), machine.short(&found["common_folder"]))
        })
        .collect();
    let want = [
        " project/fake project/fake",
        " project/old.git project/old.git",
        " project/shop.git project/shop.git",
        " project/store project/store",
        "project/far far/main/.git/worktrees/far far/main/.git",
        "project/made project/fake/worktrees/w project/fake",
        "project/main project/main/.git project/main/.git",
        "project/main/lib project/main/.git/modules/lib project/main/.git/modules/lib",
        "project/near far/bare/worktrees/near far/bare",
        "project/shop.git/inner project/shop.git/worktrees/inner project/shop.git",
        "project/tree project/main/.git/worktrees/tree project/main/.git",
    ];
    assert_eq!(repositories, want);
    let notes = notes_of(&list);
    assert_eq!(notes.len(), 4, "{notes:?}");
    assert!(notes[0].contains("far/main/.git for reading"), "{notes:?}");
    assert!(notes[1].contains("far/bare for reading"), "{notes:?}");
    let put_in = list["places"].as_array().unwrap().iter()
        .find(|place| place["kind"] == "put-in")
        .map(|place| read(&place["content"]));
    assert_eq!(put_in, Some(machine.filled(r#"{"BASE/project/main": 1}"#)));

    // A line that opens the hooks of a locked repository is refused, also of one that is not open itself.
    fs::create_dir(at("project/outlying")).unwrap();
    git(&at("project/outlying"), &["init", "-q", "--separate-git-dir", &full("far/store")]);
    for policy in ["write: [., ./shop.git/hooks]", "write: [., ./store/hooks]", "write: [., BASE/far/store/hooks]"] {
        let said = refusal_of(asked(policy, "pack"));
        assert!(said.starts_with("policy:2: "), "{said}");
    }
    // The .git of the worktree in the bare folder is not open, and the line opens only a part of that worktree.
    list_of(asked("write: [., BASE/far/bare/other/src]", "pack"));
    let closed_git = list_of(asked("write: [.]\nexclude: [.git]", "pack"));
    for locked in ["locked project/shop.git", "locked project/store"] {
        assert!(machine.describe(&closed_git).contains(&locked.to_owned()), "{locked}");
    }
    // An agent could have made a folder in worktrees/ that a line opens for writing, so it vouches for nothing.
    let open_folder = list_of(asked("write: [., BASE/far/bare/worktrees/near]", "git"));
    let places = machine.describe(&open_folder);
    assert!(places.contains(&"locked project/near/.git".to_owned()), "{places:?}");
    assert!(!places.contains(&"read far/bare".to_owned()), "{places:?}");

    // A worktree that was moved by hand inside its own repository can still be opened.
    git(&at("far"), &["clone", "-q", "--bare", "main", "own"]);
    git(&at("far/own"), &["worktree", "add", "-q", &full("far/own/was")]);
    fs::rename(at("far/own/was"), at("far/own/moved")).unwrap();
    list_of(asked("write: [., BASE/far/own/moved]", "pack"));
    let said = refusal_of(asked("write: [., BASE/far/own/moved, BASE/far/own/hooks]", "pack"));
    assert!(said.starts_with("policy:2: "), "{said}");

    // A link on the way to a git folder must be one that the agent cannot replace.
    fs::create_dir(at("project/through")).unwrap();
    symlink("store", at("project/way-to-store")).unwrap();
    fs::write(at("project/through/.git"), "gitdir: ../way-to-store\n").unwrap();
    let said = refusal_of(asked("write: [.]", "pack"));
    assert!(said.contains("project/through/.git leads through the link "), "{said}");
    assert!(said.contains("project/way-to-store"), "{said}");
    fs::remove_file(at("project/through/.git")).unwrap();

    // A .git that is itself a link locks the git folder it leads to, though the link lies in a folder only for reading.
    for folder in ["far/top", "far/wide", "far/deep/er"] {
        fs::create_dir_all(at(folder)).unwrap();
    }
    git(&at("far/wide"), &["init", "-q", "--bare", "store"]);
    symlink("store", at("far/wide/way")).unwrap();
    // Git starts the path in such a file where the link lies.
    fs::write(at("far/deep/er/file"), "gitdir: ../wide/store\n").unwrap();
    fs::write(at("far/deep/er/through"), "gitdir: ../wide/way\n").unwrap();
    fs::write(at("far/wide/file"), "gitdir: ../wide/store\n").unwrap();
    let link = at("far/top/.git");
    for (target, replaceable) in [
        ("../wide/store", None),
        ("../deep/er/file", None),
        ("../wide/file", None),
        ("../wide/way", Some("far/wide/way")),
        ("../deep/er/through", Some("far/wide/way")),
    ] {
        symlink(target, &link).unwrap();
        git(&at("far"), &["rev-parse", "--resolve-git-dir", link.to_str().unwrap()]);
        let around = asked("read: [BASE/far/top]\nwrite: [BASE/far/wide]", "pack");
        if let Some(way) = replaceable {
            let said = refusal_of(around);
            assert!(said.contains(&format!("far/top/.git leads through the link {way},")), "{target}: {said}");
        } else {
            let list = list_of(around);
            let places = machine.describe(&list);
            assert!(places.contains(&"locked far/wide/store".to_owned()), "{target}: {places:?}");
            // A file behind the link that lies in a folder open for writing is locked as well.
            if target == "../wide/file" {
                assert!(places.contains(&"locked far/wide/file".to_owned()), "{target}: {places:?}");
            }
            let notes = notes_of(&list);
            assert_eq!(notes.len(), 1, "{target}: {notes:?}");
            assert!(notes[0].starts_with("far/top/.git leads to the git folder far/wide/store,"), "{target}: {notes:?}");
            let itself = list_of(asked("read: [BASE/far/top]\nwrite: [BASE/far/wide/store]", "pack"));
            let places = machine.describe(&itself);
            assert!(places.iter().any(|place| place.starts_with("locked far/wide/store")), "{target}: {places:?}");
            let said = refusal_of(asked("read: [BASE/far/top]\nwrite: [BASE/far/wide/store/hooks]", "pack"));
            assert!(said.starts_with("policy:3: "), "{target}: {said}");
        }
        fs::remove_file(&link).unwrap();
    }
    // Such a file is locked also while it names no git folder, since an agent could make it name one.
    fs::write(at("far/wide/stale"), "gitdir: ../wide/gone\n").unwrap();
    symlink("../wide/stale", &link).unwrap();
    let stale = list_of(asked("read: [BASE/far/top]\nwrite: [BASE/far/wide]", "pack"));
    let places = machine.describe(&stale);
    assert!(places.contains(&"locked far/wide/stale".to_owned()), "{places:?}");
    fs::remove_file(&link).unwrap();

    git(&at("project"), &["clone", "-q", "--shared", &full("far/main"), "borrower"]);
    std::os::unix::fs::symlink("main", at("far/alias")).unwrap();
    // A lender behind a link is named as the repository names it, so that the line also opens the link.
    for (named, policy, is_closed) in [
        ("far/main", "write: [.]", true),
        ("far/main", "write: [.]\nread: [BASE/far/main]", false),
        ("far/alias", "write: [.]", true),
        ("far/alias", "write: [.]\nread: [BASE/far/alias/.git/objects]", false),
    ] {
        let alternates = format!("{}\n", full(&format!("{named}/.git/objects")));
        fs::write(at("project/borrower/.git/objects/info/alternates"), alternates).unwrap();
        let lender = format!("project/borrower/.git borrows objects from {named}/.git/objects, which this tent does not open");
        let list = list_of(asked(policy, "pack"));
        let warnings: Vec<String> = list["warnings"].as_array().unwrap().iter().map(|one| machine.short(one)).collect();
        assert_eq!(warnings.iter().any(|one| one.contains(&lender)), is_closed, "{policy}: {warnings:?}");
    }

    // The object files of a local clone are those of the repository it was made from, and only a cache leaves them unlocked.
    fs::create_dir(at("cache")).unwrap();
    for folder in ["cache/clone", "project/clone"] {
        git(&at("."), &["clone", "-q", &full("far/main"), folder]);
    }
    for (policy, pack, is_told) in [
        ("write: [./clone]\nread: [BASE/far/main]", "", false),
        ("read: [BASE/far/main]", "cache: [BASE/cache]", true),
    ] {
        let list = list_of(Asked { pack: pack.as_bytes(), ..asked(policy, "pack") });
        let warnings: Vec<String> = list["warnings"].as_array().unwrap().iter().map(|one| machine.short(one)).collect();
        let told = |one: &String| one.contains("open only for reading, such as far/main/.git/objects/");
        assert_eq!(warnings.iter().any(told), is_told, "{policy}: {warnings:?}");
    }

    // The login file lies in a repository that only the pack git opens.
    let login = "write: [.]\nnetwork: [{address: api.example.com, via: API_URL, allow: [GET /], \
                 login: {file: BASE/far/bare/login.json, key: token}}]";
    let said = refusal_of(asked(login, "git"));
    assert!(said.starts_with("policy:3: "), "{said}");
    assert!(said.contains("which tenter opens"), "{said}");

    fs::hard_link(at("far/main/.git/config"), at("project/copy")).unwrap();
    // A file put in over it leaves the file outside as it is.
    for policy in ["write: [.]", "write: [.]\nfiles: {BASE/far/main/.git/config: start.json}"] {
        let said = refusal_of(asked(policy, "git"));
        assert!(said.contains("project/copy"), "{policy}: {said}");
    }
}

#[test]
fn gives_the_agreed_list_once_every_pack_in_use_is_copied() {
    let example: Value = serde_json::from_str(EXAMPLE).unwrap();
    let project = Project::new("list-of-the-camp");
    let at = |path: &str| project.folder.join(path);
    for folder in ["_tenter/packs", "app", "home", "run/tenter"] {
        fs::create_dir_all(at(folder)).unwrap();
    }
    for login in ["home/one.json", "home/two.json", "home/three.json"] {
        fs::write(at(login), "{}").unwrap();
    }
    fs::write(
        at("_tenter/policy.yaml"),
        example["policy"].as_str().unwrap(),
    )
    .unwrap();
    let full = |path: &str| raw(at(path).as_os_str().as_bytes());
    let question = ListQuestion {
        tenter_folder: taken(full("_tenter")),
        project_folder: taken(raw(project.folder.as_os_str().as_bytes())),
        start_folder: taken(full("app")),
        runtime_folder: taken(full("run/tenter")),
        user: taken(raw("me")),
        only_write: None,
        without: Vec::new(),
        own_programs: Vec::new(),
        systemd_run: None,
        false_key: Some(taken(raw("false-key"))),
        with_uncopied: false,
        looser: None,
    };
    let variable = |name: &str| {
        let folder = match name {
            "HOME" => at("home"),
            "PATH" => at("bin"),
            _ => return None,
        };
        Some(folder.as_os_str().as_bytes().to_vec())
    };
    let unready = || match read_list(&question, &variable) {
        Err(Unread::Unready {
            is_cut_off,
            missing,
        }) => (is_cut_off, missing),
        _ => panic!("a pack without a copy was read"),
    };

    assert_eq!(unready(), (false, vec!["default".to_owned()]));
    fs::write(at("_tenter/packs/default.yaml"), "commands: []\n").unwrap();
    fs::create_dir_all(at(".tenter/move")).unwrap();
    assert_eq!(unready(), (true, Vec::new()));
    fs::remove_dir(at(".tenter/move")).unwrap();

    let Ok(read) = read_list(&question, &variable) else {
        panic!("the policy and its pack are not read");
    };
    let Ok(list) = read.list else {
        panic!("the lines give no list");
    };
    assert_eq!(json!(list), in_project(&example["list"], &project));
    let packs: Vec<_> = read.packs.iter().map(|pack| pack.name.as_str()).collect();
    assert_eq!(packs, ["default"]);
    assert!(read.packs[0].state == PackState::Changed);
}
