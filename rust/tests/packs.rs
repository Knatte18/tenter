//! Tests how copies of packs are made, replaced and kept, and the checksums that tell which is which.

mod lists;
mod questions;
mod tents;

use std::collections::BTreeMap;
use std::fs;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::symlink;
use std::path::Path;

use serde_json::{Value, json};

use questions::{ask, in_project};
use tenter_tent::packs::{Collection, Failure, Folders, Pack, Scope, Updated};
use tenter_tent::sha256;
use tents::{Project, reason_of};

/// The question and its answers as both sides know them.
const EXAMPLE: &str = include_str!("../../examples/packs-of-the-camp.json");

/// A word that the program does not know, and the start of the error it gives, as both sides know them.
const UNKNOWN_WORD: &str = include_str!("../../examples/unknown-word.json");

/// The folder with the shipped packs in the repository.
const SHIPPED: &str = concat!(env!("CARGO_MANIFEST_DIR"), "/src/packs/shipped");

/// What a folder holds: the content of each file by its path, and the target of each link after "-> ".
/// A folder with nothing in it is a name that ends in a slash.
type Tree = BTreeMap<Vec<u8>, Vec<u8>>;

/// Returns the tree with these files and links.
fn tree(entries: &[(&[u8], &str)]) -> Tree {
    let entries = entries.iter();
    entries
        .map(|(name, content)| (name.to_vec(), content.as_bytes().to_vec()))
        .collect()
}

/// Makes the files and links of the tree in the folder.
fn write(tree: &Tree, folder: &Path) -> io::Result<()> {
    for (name, content) in tree {
        let path = folder.join(std::ffi::OsStr::from_bytes(name));
        fs::create_dir_all(path.parent().expect("the path lies in the folder"))?;
        match content.strip_prefix(b"-> ") {
            Some(target) => symlink(std::ffi::OsStr::from_bytes(target), path)?,
            None => fs::write(path, content)?,
        }
    }
    Ok(())
}

/// Adds what lies in the folder to the tree, under names that begin with `around`.
fn add_to_tree(tree: &mut Tree, folder: &Path, around: &[u8]) -> io::Result<()> {
    for entry in fs::read_dir(folder)? {
        let entry = entry?;
        let name = [around, entry.file_name().as_bytes()].concat();
        let (path, kind) = (entry.path(), entry.file_type()?);
        if kind.is_symlink() {
            let target = fs::read_link(path)?;
            tree.insert(name, [b"-> ", target.as_os_str().as_bytes()].concat());
        } else if kind.is_dir() {
            let name = [&name, b"/".as_slice()].concat();
            if fs::read_dir(&path)?.next().is_none() {
                tree.insert(name, Vec::new());
            } else {
                add_to_tree(tree, &path, &name)?;
            }
        } else {
            tree.insert(name, fs::read(path)?);
        }
    }
    Ok(())
}

/// Returns what lies in the folder, but for the folder `records` when nothing is in it.
fn read_tree(folder: &Path) -> io::Result<Tree> {
    let mut tree = Tree::new();
    add_to_tree(&mut tree, folder, b"")?;
    tree.remove(b"records/".as_slice());
    Ok(tree)
}

/// Returns packs with earlier versions: `plain` has only a file now, and `both` has a folder too.
/// The checksums were made with the program `sha256sum`.
fn collection() -> Collection {
    Collection(vec![
        Pack {
            name: "plain",
            file: b"plain 3",
            folder: &[],
            checksums: vec![
                "3d17a8904c04a92c65f4619eedea482b6c4d24eafb9b888871526497fc9c48b9",
                // With the content "plain 2", and "old" in the file plain/old.
                "a6f40b1bafd9ae450aa7f0a74be7e97a0837101eed502e84fd37a31e9f6896df",
                "742c46192e29a8d837f0ab46c3723883464c9069efaeb20e305d7b93298ac431",
            ],
        },
        Pack {
            name: "both",
            file: b"both 2",
            folder: &[("deep/file", b"file 2")],
            checksums: vec![
                // With the content "both 1", and "file 1" in the file both/file.
                "49c1aa4049d2bfc7c4233882df6bc8ad145257294e35054b855b5103983c4711",
                "770af1bba2786ce8d7805463f1a4b05c556ff3d6f9688ef824963da9386d0f13",
            ],
        },
    ])
}

/// Brings the packs of the collection up to date in the folder.
fn bring_up_to_date(around: &Path, scope: Scope) -> (Updated, Result<(), Failure>) {
    let folders = Folders {
        packs: around.join("packs"),
        records: around.join("records"),
    };
    fs::create_dir_all(&folders.records).unwrap();
    let mut done = Updated::default();
    let names: [&[u8]; 3] = [b"plain", b"unknown", b"both"];
    let result = collection().bring_up_to_date(&names, scope, &folders, &mut done);
    (done, result)
}

#[test]
fn works_out_the_published_checksums() {
    let million = "a".repeat(1_000_000);
    // The contents and checksums are the examples that NIST publishes for SHA-256.
    let cases = [
        (
            "",
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
        ),
        (
            "abc",
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
        ),
        (
            "abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq",
            "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1",
        ),
        (
            "abcdefghbcdefghicdefghijdefghijkefghijklfghijklmghijklmnhijklmnoijklmnopjklmnopqklmnopqrlmnopqrsmnopqrstnopqrstu",
            "cf5b16a778af8380036ce59e7b0492370b249b11e8f07a51afac45037afee9d1",
        ),
        (
            &million,
            "cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0",
        ),
    ];
    for (content, want) in cases {
        let length = content.len();
        assert_eq!(
            sha256::hexadecimal(content.as_bytes()),
            want,
            "{length} bytes"
        );
    }
}

#[test]
fn replaces_old_copies_and_keeps_changed_ones() {
    let newest = tree(&[
        (b"packs/plain.yaml", "plain 3"),
        (b"packs/both.yaml", "both 2"),
        (b"packs/both/deep/file", "file 2"),
    ]);
    let own = tree(&[
        (b"records/packs/plain.yaml", "plain 3"),
        (b"records/packs/both.yaml", "both 2"),
        (b"records/packs/both/deep/file", "file 2"),
    ]);
    let old = tree(&[
        (b"packs/plain.yaml", "plain 1"),
        (b"packs/both.yaml", "both 1"),
        (b"packs/both/file", "file 1"),
    ]);
    let changed = tree(&[
        (b"packs/plain.yaml", "mine"),
        (b"packs/both.yaml", "both 1"),
        (b"packs/both/file", "mine"),
        (b"packs/both/odd\xff", "mine"),
    ]);
    let odd = tree(&[
        (b"packs/plain.yaml", "plain 3"),
        (b"packs/plain/extra", "mine"),
        (b"packs/both.yaml", "-> ../outside"),
        (b"outside", "both 1"),
        (b"records/ready", "-> ../elsewhere"),
        (b"elsewhere/file", "mine"),
    ]);
    let mut odd_with_link = odd.clone();
    odd_with_link.extend(tree(&[(b"records/packs/plain.yaml", "-> ../../outside")]));
    let with_own = |mut kept: Tree| {
        kept.extend(own.clone());
        kept
    };
    let none = Updated::default;
    let copied = |copied| Updated { copied, ..none() };
    let replaced = |replaced| Updated { replaced, ..none() };
    let kept = || Updated {
        kept: vec!["plain", "both"],
        ..none()
    };
    let old_with_folder = tree(&[
        (b"packs/plain.yaml", "plain 2"),
        (b"packs/plain/old", "old"),
    ]);
    let one_missing = tree(&[(b"packs/plain.yaml", "plain 1")]);
    let mut with_missing = newest.clone();
    with_missing.extend(one_missing.clone());
    let cases = [
        (
            "missing",
            Scope::Old,
            tree(&[]),
            copied(vec!["plain", "both"]),
            newest.clone(),
        ),
        ("newest", Scope::Old, newest.clone(), none(), newest.clone()),
        (
            "older",
            Scope::Old,
            old,
            replaced(vec!["plain", "both"]),
            newest.clone(),
        ),
        (
            "older with a folder that the newest lacks",
            Scope::Old,
            old_with_folder,
            Updated {
                copied: vec!["both"],
                ..replaced(vec!["plain"])
            },
            newest,
        ),
        (
            "changed file and changed folder",
            Scope::Old,
            changed.clone(),
            kept(),
            with_own(changed),
        ),
        (
            "folder beside a pack without one, and links",
            Scope::Old,
            odd_with_link,
            kept(),
            with_own(odd),
        ),
        (
            "only the missing",
            Scope::Missing,
            one_missing,
            copied(vec!["both"]),
            with_missing,
        ),
    ];
    for (name, scope, before, want, after) in cases {
        let project = Project::new("packs-replaced");
        write(&before, &project.folder).unwrap();
        let (done, result) = bring_up_to_date(&project.folder, scope);
        assert!(result.is_ok(), "{name}: {result:?}");
        assert_eq!(done, want, "{name}");
        assert_eq!(read_tree(&project.folder).unwrap(), after, "{name}");
    }
}

#[test]
fn finishes_a_move_that_was_cut_off() {
    let whole = tree(&[
        (b"packs/both.yaml", "both 2"),
        (b"packs/both/deep/file", "file 2"),
    ]);
    let never_shipped = tree(&[
        (b"packs/both.yaml", "both 1"),
        (b"packs/both/file", "file 1"),
        (b"records/move/both.yaml", "write: [~]"),
    ]);
    let linked = tree(&[
        (b"packs", "-> elsewhere"),
        (b"elsewhere/file", "mine"),
        (b"records/move/plain.yaml", "plain 3"),
    ]);
    // Each comes with a part of the reason why the move is not finished, or with none when it is.
    let cases = [
        (
            "before the first move",
            tree(&[
                (b"packs/both.yaml", "both 1"),
                (b"packs/both/file", "file 1"),
                (b"records/move/both.yaml", "both 2"),
                (b"records/move/both/deep/file", "file 2"),
            ]),
            Ok(whole.clone()),
        ),
        (
            "between the two moves",
            tree(&[
                (b"packs/both.yaml", "both 1"),
                (b"packs/both/deep/file", "file 2"),
                (b"records/move/both.yaml", "both 2"),
            ]),
            Ok(whole),
        ),
        (
            "pack that was never shipped",
            never_shipped,
            Err("does not know"),
        ),
        (
            "link in place of the folder for packs",
            linked,
            Err("must be a folder"),
        ),
    ];
    for (name, before, want) in cases {
        let project = Project::new("packs-moved");
        write(&before, &project.folder).unwrap();
        let folders = Folders {
            packs: project.folder.join("packs"),
            records: project.folder.join("records"),
        };
        let result =
            collection().bring_up_to_date(&[], Scope::Old, &folders, &mut Updated::default());
        let after = match want {
            Ok(after) => {
                assert!(result.is_ok(), "{name}: {result:?}");
                after
            }
            Err(reason) => {
                let said = String::from_utf8(result.expect_err(name).reason).unwrap();
                assert!(said.contains(reason), "{name}: {said}");
                before
            }
        };
        assert_eq!(read_tree(&project.folder).unwrap(), after, "{name}");
    }
}

#[test]
fn copies_the_missing_packs_in_the_agreed_form() {
    let project = Project::new("packs-asked");
    let packs = project.folder.join("_tenter/packs");
    fs::create_dir_all(&packs).unwrap();
    fs::create_dir(project.folder.join(".tenter")).unwrap();
    // The pack claude is of its first version, whose text for the tent had another name, and go is changed.
    let first =
        Path::new(env!("CARGO_MANIFEST_DIR")).join("../internal/cli/testdata/first-claude-pack");
    let mut before = read_tree(&first).unwrap();
    let text = before.remove(b"claude/tent-text.md".as_slice()).unwrap();
    before.insert(b"claude/CLAUDE.md".to_vec(), text);
    before.extend(tree(&[(b"go.yaml", "read: [/old]")]));
    write(&before, &packs).unwrap();
    let example: Value = serde_json::from_str(EXAMPLE).unwrap();
    let mut question = in_project(&example["question"], &project);
    let word = "copy-missing-packs";
    let answer = |question: &Value| -> Value {
        let ended = ask(&project, &[word, "9"], question);
        assert!(ended.status.success(), "{ended:?}");
        serde_json::from_slice(&ended.stdout).unwrap()
    };
    let expected = |name: &str| in_project(&example["answers"][name], &project);

    assert_eq!(answer(&question), expected("done"));
    // Those that were there stay, also the one that nobody has changed.
    let mut after = read_tree(&packs).unwrap();
    after.remove(b"default.yaml".as_slice()).unwrap();
    assert_eq!(after, before);
    fs::remove_file(packs.join("default.yaml")).unwrap();
    fs::create_dir(packs.join("default")).unwrap();
    assert_eq!(answer(&question), expected("failed"));

    // Every shipped pack is copied whole, and the copy counts as the newest version.
    fs::remove_dir_all(&packs).unwrap();
    let shipped = read_tree(Path::new(SHIPPED)).unwrap();
    let names = shipped
        .keys()
        .filter_map(|name| name.strip_suffix(b".yaml"));
    question["packs"] = names.map(lists::raw).collect();
    let copied = answer(&question)["copied"].clone();
    let copied: Value = copied
        .as_array()
        .unwrap()
        .iter()
        .map(|pack| pack["name"].clone())
        .collect();
    assert_eq!(copied, question["packs"]);
    assert_eq!(read_tree(&packs).unwrap(), shipped);
    assert_eq!(answer(&question), json!({"copied": [], "error": null}));

    let without_lock = reason_of(&ask(&project, &[word, "8"], &question));
    assert!(without_lock.contains("the lock"), "{without_lock}");
    let mut with_more = question.clone();
    with_more["new"] = json!(1);
    for wrong in [json!({}), with_more] {
        let reason = reason_of(&ask(&project, &[word, "9"], &wrong));
        assert!(reason.contains("wrong form"), "{wrong}: {reason}");
    }

    let unknown: Value = serde_json::from_str(UNKNOWN_WORD).unwrap();
    let error = unknown["error"].as_str().unwrap();
    let start = error.strip_prefix("tenter: error: ").unwrap();
    let reason = reason_of(&ask(
        &project,
        &[unknown["word"].as_str().unwrap()],
        &json!({}),
    ));
    assert!(reason.starts_with(start), "{reason}");
}
