//! Makes real tents with every kind of place, and shows that a mount that did not land stops the start.

mod lists;
mod tents;

use std::fs;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::PermissionsExt;

use serde_json::{Value, json};

use lists::{link, place, raw};
use tents::{Project, USUAL_LIMITS};

/// Returns a place that holds a ready-made file with the content.
fn put_in(path: impl AsRef<[u8]>, content: &str) -> Value {
    json!({"path": raw(path), "kind": "put-in", "target": null, "content": raw(content)})
}

/// Returns the links of the system that lie outside, as places of the kind link.
fn system_links() -> Vec<(Vec<u8>, Value)> {
    let mut links = Vec::new();
    for path in ["/bin", "/lib", "/lib64", "/sbin"] {
        if let Ok(target) = fs::read_link(path) {
            links.push((
                path.as_bytes().to_vec(),
                link(path, target.as_os_str().as_bytes()),
            ));
        }
    }
    links
}

/// Returns the places of the entries as a list needs them: sorted by path, part by part between the slashes.
fn sorted_places(mut entries: Vec<(Vec<u8>, Value)>) -> Value {
    entries.sort_by(|one, other| {
        one.0
            .split(|&byte| byte == b'/')
            .cmp(other.0.split(|&byte| byte == b'/'))
    });
    entries.into_iter().map(|(_, value)| value).collect()
}

#[test]
fn every_kind_of_place_behaves_in_the_tent() {
    let project = Project::new("places-kinds");
    let folder = project.folder.clone();
    fs::write(folder.join("readfile"), "read-me").unwrap();
    fs::write(folder.join("lockfile"), "lock-me").unwrap();
    fs::write(folder.join("secret"), "secret-bytes").unwrap();
    fs::create_dir(folder.join("hollow")).unwrap();
    fs::write(folder.join("hollow/inside"), "hidden").unwrap();

    let at = |name: &str| folder.join(name).as_os_str().as_bytes().to_vec();
    let mut entries = vec![
        (b"/usr".to_vec(), place("/usr", "read")),
        (at(""), place(folder.as_os_str().as_bytes(), "write")),
        (at("readfile"), place(at("readfile"), "read")),
        (at("lockfile"), place(at("lockfile"), "locked")),
        (at("secret"), place(at("secret"), "closed-file")),
        (at("hollow"), place(at("hollow"), "empty-folder")),
        (b"/tmp/made".to_vec(), put_in("/tmp/made", "made-content")),
    ];
    entries.extend(system_links());

    let script = r#"
printf 'read=%s\n' "$(cat readfile)"
printf 'locked=%s\n' "$(cat lockfile)"
printf 'made=%s\n' "$(cat /tmp/made)"
printf 'hollow=[%s]\n' "$(ls -A hollow)"
printf 'secret=[%s]\n' "$(cat secret 2>/dev/null)"
echo wrote >written && printf 'write=ok\n'
"#;
    let mut list = project.list(script);
    list["places"] = sorted_places(entries);

    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let out = String::from_utf8_lossy(&ended.stdout);
    let errors = String::from_utf8_lossy(&ended.stderr);
    assert_eq!(ended.status.code(), Some(0), "{out}{errors}");
    // The put-in and the closed and empty places show a copy or nothing, never what lies on the real disk.
    for want in [
        "read=read-me",
        "locked=lock-me",
        "made=made-content",
        "hollow=[]",
        "secret=[]",
        "write=ok",
    ] {
        assert!(out.contains(want), "{want:?} missing from:\n{out}{errors}");
    }
}

#[test]
fn a_folder_swapped_for_a_link_while_the_tent_is_made_stops_the_start() {
    let project = Project::new("places-swap");
    let folder = project.folder.clone();
    fs::create_dir(folder.join("shut")).unwrap();
    fs::write(folder.join("shut/inside"), "hidden").unwrap();
    // The swapped link leads into this folder, so bwrap still makes the tent and the check of the mounts catches it.
    fs::create_dir(folder.join("elsewhere")).unwrap();

    let entries = {
        let mut entries = vec![
            (b"/usr".to_vec(), place("/usr", "read")),
            (
                folder.as_os_str().as_bytes().to_vec(),
                place(folder.as_os_str().as_bytes(), "write"),
            ),
            (
                folder.join("shut").as_os_str().as_bytes().to_vec(),
                place(folder.join("shut").as_os_str().as_bytes(), "closed-folder"),
            ),
        ];
        entries.extend(system_links());
        entries
    };
    let mut list = project.list("echo started");
    list["places"] = sorted_places(entries);

    // Without a swap, the tent is made and the program runs.
    let plain = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let plain_out = String::from_utf8_lossy(&plain.stdout);
    assert_eq!(
        plain.status.code(),
        Some(0),
        "{}",
        String::from_utf8_lossy(&plain.stderr)
    );
    assert!(plain_out.contains("started"), "{plain_out}");

    // A stand-in for bwrap swaps the closed folder for a link after tenter-tent has opened what it mounts.
    let stand_in = project.around.join("bwrap");
    let script = format!(
        "#!/bin/sh\nset -e\ncd '{folder}'\nmv shut gone\nln -s elsewhere shut\nexec /usr/bin/bwrap \"$@\"\n",
        folder = folder.display(),
    );
    fs::write(&stand_in, script).unwrap();
    fs::set_permissions(&stand_in, fs::Permissions::from_mode(0o755)).unwrap();
    list["bwrap"] = raw(stand_in.as_os_str().as_bytes());

    let swapped = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let errors = String::from_utf8_lossy(&swapped.stderr);
    assert_eq!(swapped.status.code(), Some(125), "{errors}");
    let want = format!("the mount of {}/shut", folder.display());
    assert!(errors.contains(&want), "{errors}");
    assert!(
        !String::from_utf8_lossy(&swapped.stdout).contains("started"),
        "the program ran"
    );
}
