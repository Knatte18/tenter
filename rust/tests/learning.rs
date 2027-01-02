//! Tests what is read from the lines about a program's calls, and which pack is made of it.

mod bounds;
#[expect(dead_code, reason = "this file uses only a part of it")]
mod lists;
mod tents;

use std::collections::BTreeSet;
use std::fmt::Write;
use std::fs::{self, Permissions};
use std::os::unix::fs::{PermissionsExt, symlink};

use bounds::bounds_of;
use tenter::learn::{Ground, Proposal, Uses, read_uses};
use tents::Project;

/// Returns the lines as `strace` writes them, with each text in hexadecimal digits.
/// A text stands between two `'` in them, and the path of an open file or folder between two `|`.
fn told(lines: &str) -> String {
    let mut written = String::new();
    let mut around = None;
    for sign in lines.chars() {
        match (around, sign) {
            (None, '\'' | '|') => {
                around = Some(sign);
                written.push(if sign == '|' { '<' } else { '"' });
            }
            (Some(end), _) if end == sign => {
                around = None;
                written.push(if sign == '|' { '>' } else { '"' });
            }
            (Some(_), _) => {
                for byte in sign.to_string().bytes() {
                    write!(written, "\\x{byte:02x}").unwrap();
                }
            }
            (None, _) => written.push(sign),
        }
    }
    written
}

/// Returns what the lines say about a program that starts in `/p`.
fn uses_in(lines: &str) -> Uses {
    read_uses(lines.as_bytes(), b"/p").unwrap()
}

#[test]
fn reads_each_path_from_the_folder_that_its_process_stands_in() {
    let long = format!(
        "7 {}7 open('/p/after', O_RDONLY) = 3\n",
        "x".repeat(1 << 18)
    );
    let cases: [(&str, String, &[&str]); 7] = [
        (
            "the folder in the call",
            told("7 openat(AT_FDCWD|/p|, 'a', O_RDONLY) = 3|/p/a|\n7 newfstatat(4|/q|, 'b', {st_mode=0}, 0) = 0\n"),
            &["/p/a", "/q/b"],
        ),
        (
            "after a change of folder",
            told("7 chdir('no') = 0\n7 open('a', O_RDONLY) = -1 ENOENT (No such file)\n7 chdir('none') = -1 ENOENT (No)\n7 access('b', R_OK) = 0\n"),
            &["/p/no", "/p/no/a", "/p/no/b", "/p/no/none"],
        ),
        (
            "a child whose lines come first",
            told("7 chdir('/q') = 0\n7 vfork( <unfinished ...>\n8 open('a', O_RDONLY) = 3\n7 <... vfork resumed>) = 8\n8 open('b', O_RDONLY <unfinished ...>\n8 <... open resumed>) = 3\n"),
            &["/q", "/q/a", "/q/b"],
        ),
        (
            "a name that looks like another line",
            told("7 open('/p/a\n7 open(\"/forged\", O_RDONLY) = 3', O_RDONLY) = 3\n"),
            &["/p/a\n7 open(\"/forged\", O_RDONLY) = 3"],
        ),
        (
            "lines that the program wrote itself",
            "7 open(\"/forged\", O_RDONLY) = 3\nopen\n7 (\"\\x2f\") = 0\n7 open(\"\\x2f\\x6\", 0) = 3\n7 open(\"\\x2f\"..., 0) = 3\n".to_owned(),
            &[],
        ),
        ("a line that never ends", told(&long), &[]),
        ("a text that is cut off", told("7 open('/p/a', O_RDONLY) = 3\n7 open('/p/b'"), &["/p/a"]),
    ];
    for (name, lines, want) in cases {
        let uses = uses_in(&lines);
        let paths: Vec<String> = uses
            .paths
            .keys()
            .map(|path| String::from_utf8_lossy(path).into_owned())
            .collect();
        assert_eq!(paths, want, "{name}");
    }
}

/// What a program did, and what is proposed for it. `HOME` stands for the home folder, and `BASE` for the one around it.
struct Case {
    name: &'static str,
    /// The lines of the policy.
    policy: &'static str,
    lines: &'static str,
    /// The pack without its first line.
    pack: &'static str,
    left_out: &'static [&'static str],
}

/// Makes the files that the cases use, in a home folder beside the project.
fn make_files(project: &Project) {
    let at = |name: &str| project.around.join(name);
    for folder in ["project/_tenter/packs", "runtime"] {
        fs::create_dir_all(at(folder)).unwrap();
    }
    fs::write(at("project/_tenter/packs/default.yaml"), "commands: []\n").unwrap();
    let files = [
        "one",
        "two",
        "three",
        "notes/a/f",
        "notes/b/f",
        "notes/c",
        "somebody/file",
        "closed/x",
        ".ssh/key",
        ".config/a/f",
        ".config/b/f",
        ".config/c/f",
        "odd\nread: [~]",
    ];
    let files = files.map(|name| at("home").join(name));
    for file in files
        .into_iter()
        .chain(["tool", "git"].map(|name| at("programs/bin").join(name)))
    {
        fs::create_dir_all(file.parent().unwrap()).unwrap();
        fs::write(&file, "").unwrap();
        fs::set_permissions(&file, Permissions::from_mode(0o755)).unwrap();
    }
    symlink(at("home/.ssh"), at("home/keys")).unwrap();
    symlink(at("home/.config"), at("home/settings")).unwrap();
}

#[test]
fn proposes_what_a_person_would_write_and_never_what_is_too_wide() {
    let project = Project::new("learning-proposes");
    make_files(&project);
    let base = project.around.to_str().unwrap();
    let cases = [
        Case {
            name: "files right in the home folder stay by themselves",
            policy: "",
            lines: "7 open('HOME/one', O_RDONLY) = 3\n7 open('HOME/two', O_RDONLY) = 3\n7 open('HOME/three', O_RDONLY) = 3\n",
            pack: "read:\n  - ~/one\n  - ~/three\n  - ~/two\n",
            left_out: &[],
        },
        Case {
            name: "so do those in a folder that many programs share",
            policy: "",
            lines: "7 open('HOME/.config/a/f', O_RDONLY) = 3\n7 open('HOME/.config/b/f', O_RDONLY) = 3\n7 open('HOME/.config/c/f', O_RDONLY) = 3\n",
            pack: "read:\n  - ~/.config/a/f\n  - ~/.config/b/f\n  - ~/.config/c/f\n",
            left_out: &[],
        },
        Case {
            name: "three things in a folder stand for it",
            policy: "",
            lines: "7 open('HOME/notes/a/f', O_RDONLY) = 3\n7 open('HOME/notes/b/f', O_RDONLY) = 3\n7 access('HOME/notes/c', R_OK) = -1 ENOENT (No)\n",
            pack: "read:\n  - ~/notes\n",
            left_out: &[],
        },
        Case {
            name: "what is missing outside, only looked at or open already needs nothing",
            policy: "read: [~/notes]\nwrite: [.]",
            lines: "7 access('HOME/none', R_OK) = -1 ENOENT (No)\n7 stat('HOME', {st_mode=0}) = 0\n7 open('HOME/notes/c', O_RDONLY) = 3\n7 open('BASE/project/own', O_RDWR|O_CREAT, 0666) = 3\n7 unlink('HOME/closed/lock') = -1 ENOENT (No)\n7 open('/etc/passwd', O_RDONLY) = 3\n7 rename('HOME/closed/a', 'HOME/closed/b') = -1 ENOENT (No)\n",
            pack: "",
            left_out: &[],
        },
        Case {
            name: "no line can or may open these",
            policy: "exclude: [~/closed/]",
            lines: "7 open('HOME/somebody/file', O_RDONLY) = 3\n7 open('HOME/closed/x', O_RDONLY) = -1 ENOENT (No)\n7 stat('HOME/odd\nread: [~]', 0) = -1 ENOENT (No)\n7 open('HOME/new', O_WRONLY|O_CREAT, 0666) = 3\n",
            pack: "",
            left_out: &["~/closed/x", "~/new", "~/odd\nread: [~]", "~/somebody/file"],
        },
        Case {
            name: "programs have their names, and git a pack of its own",
            policy: "",
            lines: "7 execve('BASE/programs/bin/tool', [], 0) = 0\n7 execve('BASE/programs/bin/git', [], 0) = 0\n",
            pack: "commands:\n  - tool\n",
            left_out: &[],
        },
        Case {
            name: "a folder that was made is written in",
            policy: "",
            lines: "7 mkdir('HOME/made', 0777) = 0\n7 open('HOME/made/f', O_WRONLY|O_CREAT, 0666) = 3\n",
            pack: "write:\n  - ~/made\n",
            left_out: &[],
        },
        Case {
            name: "so is one in which something was only looked for",
            policy: "",
            lines: "7 mkdir('HOME/made', 0777) = 0\n7 access('HOME/made/x', F_OK) = -1 ENOENT (No)\n",
            pack: "write:\n  - ~/made\n",
            left_out: &[],
        },
        Case {
            name: "a link to a folder that many programs share opens nothing",
            policy: "",
            lines: "7 open('HOME/settings', O_RDONLY) = 3\n",
            pack: "",
            left_out: &["~/settings"],
        },
        Case {
            name: "making a folder that is there outside changes nothing",
            policy: "",
            lines: "7 mkdir('HOME/notes', 0777) = -1 EROFS (Read-only file system)\n",
            pack: "read:\n  - ~/notes\n",
            left_out: &[],
        },
        Case {
            name: "a place for logins is named, also through a link",
            policy: "",
            lines: "7 open('HOME/keys/key', O_RDONLY) = -1 ENOENT (No)\n",
            pack: "",
            left_out: &[],
        },
    ];
    for case in cases {
        let bounds = bounds_of(&project, case.policy);
        let folder = project.folder.to_str().unwrap();
        // The sign between two flags is also the one that stands around a path.
        let lines = case.lines.replace("|O_CREAT", "+O_CREAT");
        let lines = lines.replace("HOME", "BASE/home").replace("BASE", base);
        let ground = Ground {
            bounds: &bounds,
            project_folder: folder.as_bytes(),
            user: b"somebody",
        };
        let lines = told(&lines).replace("+O_CREAT", "|O_CREAT");
        let proposal = Proposal::of(&uses_in(&lines), &BTreeSet::new(), &ground);
        let name = case.name;
        let pack = proposal.pack();
        assert_eq!(pack.split_once('\n').unwrap().1, case.pack, "{name}");
        assert_eq!(proposal.is_empty(), case.pack.is_empty(), "{name}");
        let left_out: Vec<String> = proposal
            .left_out
            .keys()
            .map(|path| String::from_utf8_lossy(path).into_owned())
            .collect();
        assert_eq!(left_out, case.left_out, "{name}");
        assert_eq!(proposal.needs_git, case.lines.contains("git"), "{name}");
        assert_eq!(
            proposal.logins.contains(".ssh"),
            case.lines.contains("keys"),
            "{name}"
        );
    }
}

#[test]
fn proposes_only_addresses_that_are_not_open_and_that_a_line_can_hold() {
    let project = Project::new("learning-addresses");
    make_files(&project);
    let bounds = bounds_of(&project, "network: [open.example]");
    let asked = [
        "open.example",
        "below.open.example",
        "new.example",
        "new.example:8080",
        "8.8.8.8",
        "localhost",
        "localhost:80",
        "[::1]:80",
        "?",
    ];
    let ground = Ground {
        bounds: &bounds,
        project_folder: b"/p",
        user: b"",
    };
    let asked = asked.map(str::to_owned).into();
    let proposal = Proposal::of(&Uses::default(), &asked, &ground);
    let want = "network:\n  - new.example\n  - 'new.example:8080'\n";
    assert_eq!(proposal.pack().split_once('\n').unwrap().1, want);
    let left_out: Vec<&[u8]> = proposal.left_out.keys().map(Vec::as_slice).collect();
    let want: [&[u8]; 5] = [b"8.8.8.8", b"?", b"[::1]:80", b"localhost", b"localhost:80"];
    assert_eq!(left_out, want);
}
