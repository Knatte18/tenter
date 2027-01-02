//! Tests that the network log is read in the form that it is written in, and that nothing else is taken for it.

use std::collections::BTreeMap;
use std::fs;
use std::io::ErrorKind;
use std::os::unix::fs::symlink;
use std::path::{Path, PathBuf};

use rustix::fs::{CWD, Mode, mkfifoat};
use serde_json::Value;

use tenter::log::{Line, read};

const LOG: &str = include_str!("../../examples/network-log.json");

/// Makes an empty folder. No two tests may give the same name.
fn empty_folder(name: &str) -> PathBuf {
    let folder = Path::new(env!("CARGO_TARGET_TMPDIR")).join(name);
    match fs::remove_dir_all(&folder) {
        Err(error) if error.kind() != ErrorKind::NotFound => panic!("{error}"),
        _ => {}
    }
    fs::create_dir_all(&folder).unwrap();
    folder
}

/// Returns the lines of the log in the folder, and the text of each fault, with the folder as `HERE`.
fn all_lines(folder: &Path) -> (Vec<Line>, Vec<String>) {
    let (mut lines, mut faults) = (Vec::new(), Vec::new());
    let here = folder.to_str().unwrap();
    read(folder, |line| {
        match line {
            Ok(line) => lines.push(line),
            Err(fault) => {
                faults.push(String::from_utf8(fault.text).unwrap().replace(here, "HERE"));
            }
        }
        Ok(())
    })
    .unwrap();
    (lines, faults)
}

/// Returns the texts in the array of the example.
fn texts<'a>(example: &'a Value, name: &str) -> Vec<&'a str> {
    let texts = example[name].as_array().unwrap().iter();
    texts.map(|text| text.as_str().unwrap()).collect()
}

/// Returns a line that holds nothing but the time.
fn line_at(time: &str) -> Line {
    Line {
        time: time.parse().unwrap(),
        folder: String::new(),
        tent: String::new(),
        address: String::new(),
        method: String::new(),
        path: String::new(),
        outcome: String::new(),
        count: 0,
        counts: None,
        is_full: false,
    }
}

#[test]
fn the_log_is_read_in_the_agreed_form() {
    let example: Value = serde_json::from_str(LOG).unwrap();
    let written = texts(&example, "lines").join("\n") + "\n";
    let of_nrk = |time| Line {
        folder: "app".into(),
        tent: "1".into(),
        address: "nrk.no".into(),
        outcome: "let through".into(),
        ..line_at(time)
    };
    let counts = [
        ("let through", 1),
        ("not reached", 1),
        ("refused, not listed", 1),
    ];
    let counts: BTreeMap<String, u64> = counts.map(|(name, count)| (name.into(), count)).into();
    let want = [
        of_nrk("2000-01-01T00:00:00Z"),
        Line {
            folder: "app".into(),
            tent: "1".into(),
            address: "api.example.com:8443".into(),
            method: "GET".into(),
            path: "/a".into(),
            outcome: "refused, not listed under allow".into(),
            ..line_at("2000-01-01T00:00:01.5Z")
        },
        Line {
            folder: "/home/me/docs".into(),
            tent: "2".into(),
            outcome: "refused, in a form that no line opens".into(),
            ..line_at("2000-01-01T00:00:01.5Z")
        },
        Line {
            count: 2,
            ..of_nrk("2000-01-01T00:01:00Z")
        },
        Line {
            is_full: true,
            ..line_at("2000-01-01T00:01:00Z")
        },
        Line {
            counts: Some(counts),
            ..line_at("2000-01-01T00:01:01.5Z")
        },
    ];

    let days = texts(&example, "names_of_days");
    let others = texts(&example, "other_names");
    let names = days.iter().map(|name| (name, want.as_slice()));
    for (name, want) in names.chain(others.iter().map(|name| (name, [].as_slice()))) {
        let folder = empty_folder("log-in-the-agreed-form");
        fs::write(folder.join(name), &written).unwrap();
        let (lines, faults) = all_lines(&folder);
        assert_eq!(lines, want, "{name}");
        assert_eq!(faults, [""; 0], "{name}");
    }
}

#[test]
fn what_cannot_be_read_is_told_and_the_rest_is_read() {
    let folder = empty_folder("log-with-faults");
    let line = |day: u8| format!("{{\"time\":\"2000-01-0{day}T00:00:00Z\"}}\n");
    let long = "x".repeat(100_000);
    let at = |day: u8| folder.join(format!("network-2000-01-0{day}.log"));
    fs::write(at(1), line(1) + "[\"broken\"]\n" + &line(2)).unwrap();
    fs::write(at(2), line(3) + &long + "\n" + &line(4)).unwrap();
    symlink(at(1), at(3)).unwrap();
    mkfifoat(CWD, at(4), Mode::RUSR | Mode::WUSR).unwrap();
    fs::create_dir(at(5)).unwrap();
    fs::write(at(6), line(6)).unwrap();

    let (lines, faults) = all_lines(&folder);
    let want = [1, 2, 3, 6].map(|day| line_at(&format!("2000-01-0{day}T00:00:00Z")));
    assert_eq!(lines, want);
    let want = [
        "HERE/network-2000-01-01.log:2 cannot be read: ",
        "HERE/network-2000-01-02.log:2 is too long",
        "HERE/network-2000-01-03.log must be an ordinary file: remove it",
        "HERE/network-2000-01-04.log must be an ordinary file: remove it",
        "HERE/network-2000-01-05.log must be an ordinary file: remove it",
    ];
    assert_eq!(faults.len(), want.len(), "{faults:?}");
    for (fault, want) in faults.iter().zip(want) {
        assert!(fault.starts_with(want), "{fault}");
    }

    let link = empty_folder("log-behind-a-link").join("link");
    symlink(&folder, &link).unwrap();
    let (lines, faults) = all_lines(&link);
    assert_eq!(lines, []);
    assert_eq!(
        faults,
        ["HERE must be a folder, and not a link or a file: remove it"]
    );
    assert_eq!(all_lines(&folder.join("missing")), (vec![], vec![]));
}
