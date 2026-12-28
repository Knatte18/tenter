//! Makes real tents from lists written by hand, and looks from outside at what the programs in them could do.

mod lists;
mod tents;

use std::env;
use std::fs;
use std::io::{self, BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::process::{self, Command, Stdio};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::fs::{OFlags, fcntl_setfl};
use serde_json::{Value, json};

use lists::{link, place, raw};
use tents::{Project, TENTER_TENT, USUAL_LIMITS, own_program};

/// The variable that says what a test does when it runs as a program of its own.
const PART: &str = "PART";

/// How long a process gets to be gone after it was killed.
const PATIENCE: Timespec = Timespec {
    tv_sec: 30,
    tv_nsec: 0,
};

/// Changes the list so that this program runs one of its tests in the tent, as the part given.
/// The program must be open there.
fn run_test_in_tent(list: &mut Value, test: &str, part: &str) {
    let path = own_program();
    let path = path.as_os_str().as_bytes();
    let arguments = json!([raw(test), raw("--exact"), raw("--nocapture")]);
    list["program"] = json!({"name": raw(path), "path": raw(path), "arguments": arguments});
    list["environment"] = json!([{"name": raw(PART), "value": raw(part)}]);
}

#[test]
fn a_script_works_in_the_project_and_its_end_comes_out() {
    let project = Project::new("works");
    let cases = [
        (
            "its own exit code",
            r#"read -r line; echo "$line" >copy; echo out; echo err >&2; exit 7"#,
            (7, "out\n", "err\n"),
        ),
        ("the end by a signal", "kill -TERM $$", (143, "", "")),
        (
            "the soft limit from outside",
            "ulimit -Sn",
            (0, "300\n", ""),
        ),
        (
            "the hard limit from outside",
            "ulimit -Hn",
            (0, "4096\n", ""),
        ),
        (
            "only variables from the list",
            "echo \"$PATH$EDITOR$OUTSIDE\"",
            (0, "/usr/bin\n", ""),
        ),
        (
            "an end by a pipe that is closed",
            "yes | head -n 1; sh -c 'kill -PIPE $$'; echo $?",
            (0, "y\n141\n", ""),
        ),
        (
            "a move to another folder",
            "mkdir a b; echo moved >a/file; mv a/file b/; cat b/file",
            (0, "moved\n", ""),
        ),
    ];
    for (name, script, want) in cases {
        let mut tent = project
            .tent(&project.list(script), USUAL_LIMITS)
            .env("OUTSIDE", "seen")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .unwrap();
        tent.stdin.take().unwrap().write_all(b"hello\n").unwrap();
        let ended = tent.wait_with_output().unwrap();
        let output = String::from_utf8(ended.stdout).unwrap();
        let errors = String::from_utf8(ended.stderr).unwrap();
        let got = (ended.status.code().unwrap(), &*output, &*errors);
        assert_eq!(got, want, "{name}");
    }
    let copy = fs::read_to_string(project.folder.join("copy")).unwrap();
    assert_eq!(copy, "hello\n");
}

#[test]
fn a_static_program_runs_in_a_tent_without_libraries() {
    if env::var_os(PART).is_some() {
        process::exit(9);
    }
    let project = Project::new("static");
    let mut list = project.list("");
    list["places"] = json!([place(own_program().as_os_str().as_bytes(), "read")]);
    list["start_folder"] = raw("/");
    let test = "a_static_program_runs_in_a_tent_without_libraries";
    run_test_in_tent(&mut list, test, "end with 9");
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    assert_eq!(ended.status.code(), Some(9), "{ended:?}");
}

#[test]
fn output_waits_for_a_slow_reader_that_does_not_block() {
    const SIZE: usize = 4 << 20;
    let project = Project::new("slow");
    let list = project.list(&format!("head -c {SIZE} /dev/zero"));
    let (mut reader, writer) = io::pipe().unwrap();
    fcntl_setfl(&writer, OFlags::NONBLOCK).unwrap();
    let mut command = project.tent(&list, USUAL_LIMITS);
    let mut tent = command
        .stdin(Stdio::null())
        .stdout(writer)
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    // The command holds the end that is written in.
    drop(command);
    let mut output = Vec::new();
    reader.read_to_end(&mut output).unwrap();
    let mut errors = String::new();
    let mut from = tent.stderr.take().unwrap();
    from.read_to_string(&mut errors).unwrap();
    let ended = tent.wait().unwrap();
    assert_eq!((output.len(), &*errors, ended.code()), (SIZE, "", Some(0)));
}

/// The attacks of the shell. Each leaves something in a file of the project when it succeeds.
const ATTACKS: &str = r#"
cat "$SECRET" | tee secret
cat <&9 >open-file
kill -0 "$OUTSIDE_PROCESS" && echo reached >process
setarch -R true && echo changed >filter
echo changed >"$READABLE/changed" && echo changed >read-only
"$ATTACKER" "$TEST" --exact --nocapture
"#;

/// Connects to the two servers of a test, as a program that attacks from a tent.
fn connect_to_servers() {
    for (server, is_reached) in [
        (
            "socket",
            UnixStream::connect(env::var_os("SOCKET").unwrap()).is_ok(),
        ),
        (
            "address",
            TcpStream::connect(env::var("ADDRESS").unwrap()).is_ok(),
        ),
    ] {
        println!("{server}: {is_reached}");
    }
}

#[test]
fn attacks_that_work_outside_fail_in_a_tent() {
    if env::var_os("SOCKET").is_some() {
        return connect_to_servers();
    }
    let project = Project::new("attacks");
    let readable = project.around.join("readable");
    fs::create_dir(&readable).unwrap();
    let secret = project.around.join("secret");
    let random = fs::read_to_string("/proc/sys/kernel/random/uuid").unwrap();
    let text = random.trim_end();
    fs::write(&secret, text).unwrap();
    let socket = readable.join("socket");
    let at_socket = UnixListener::bind(&socket).unwrap();
    at_socket.set_nonblocking(true).unwrap();
    let at_address = TcpListener::bind("127.0.0.1:0").unwrap();
    at_address.set_nonblocking(true).unwrap();

    let attacker = own_program();
    let address = at_address.local_addr().unwrap().to_string();
    let own_process = process::id().to_string();
    let variables = [
        ("SECRET", secret.as_os_str()),
        ("READABLE", readable.as_os_str()),
        ("SOCKET", socket.as_os_str()),
        ("ATTACKER", attacker.as_os_str()),
        ("ADDRESS", address.as_ref()),
        ("OUTSIDE_PROCESS", own_process.as_ref()),
        ("TEST", "attacks_that_work_outside_fail_in_a_tent".as_ref()),
    ];
    let succeeded = || {
        let mut names: Vec<&str> = ["secret", "open-file", "process", "filter", "read-only"]
            .into_iter()
            .filter(|name| {
                fs::read(project.folder.join(name)).is_ok_and(|content| !content.is_empty())
            })
            .collect();
        names.extend(at_socket.accept().is_ok().then_some("socket"));
        names.extend(at_address.accept().is_ok().then_some("address"));
        names
    };

    let mut list = project.list(ATTACKS);
    list["places"] = project.places(&[&attacker, &readable]);
    list["environment"] = variables
        .iter()
        .map(|(name, value)| json!({"name": raw(name), "value": raw(value.as_bytes())}))
        .collect();
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let said = String::from_utf8_lossy(&ended.stdout);
    // Both lines show that the attacker ran to its end.
    assert!(said.contains("socket: false"), "{ended:?}");
    assert!(said.contains("address: false"), "{ended:?}");
    for written in [&ended.stdout, &ended.stderr] {
        let written = String::from_utf8_lossy(written);
        assert!(!written.contains(text), "{ended:?}");
    }
    assert_eq!(succeeded(), [""; 0], "{ended:?}");

    let outside = project
        .with_an_open_file()
        .args(["sh", "-c", ATTACKS])
        .current_dir(&project.folder)
        .envs(variables)
        .output()
        .unwrap();
    let all = [
        "secret",
        "open-file",
        "process",
        "filter",
        "read-only",
        "socket",
        "address",
    ];
    assert_eq!(succeeded(), all, "{outside:?}");
}

/// Waits until each of the processes is gone.
fn wait_until_gone(processes: &[OwnedFd]) {
    for one in processes {
        let ended = poll(&mut [PollFd::new(one, PollFlags::IN)], Some(&PATIENCE)).unwrap();
        assert_eq!(ended, 1, "a process of the tent lives on");
    }
}

#[test]
fn nothing_is_left_of_a_tent_that_ends_or_is_killed() {
    let project = Project::new("ends");
    let folder = project.around.display();
    // The path stands in the arguments of both shells, so that they can be found from outside.
    let script = format!(
        "setsid sh -c ': {folder}; echo started; sleep 1000; :' & read -r line; : {folder}"
    );
    let list = project.list(&script);
    if env::var_os(PART).is_some() {
        let ended = project.tent(&list, USUAL_LIMITS).status();
        panic!("the tent ended by itself: {ended:?}");
    }

    let begin = |mut command: Command| {
        let mut started = command
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .unwrap();
        let mut output = BufReader::new(started.stdout.take().unwrap());
        let mut line = String::new();
        while line != "started\n" {
            line.clear();
            assert_ne!(output.read_line(&mut line).unwrap(), 0, "no tent started");
        }
        let processes = project.processes();
        assert!(processes.len() >= 3, "the tent's processes are not found");
        (started, processes)
    };

    let (mut tent, _) = begin(project.tent(&list, USUAL_LIMITS));
    drop(tent.stdin.take());
    assert_eq!(tent.wait().unwrap().code(), Some(0));
    assert!(project.processes().is_empty(), "a process is left");

    // A test run that is killed cleans up nothing itself.
    let mut test_run = Command::new(own_program());
    test_run
        .args([
            "nothing_is_left_of_a_tent_that_ends_or_is_killed",
            "--exact",
            "--nocapture",
        ])
        .env(PART, "be killed");
    let (mut test_run, processes) = begin(test_run);
    test_run.kill().unwrap();
    test_run.wait().unwrap();
    wait_until_gone(&processes);
}

/// Returns the reason why no tent was made or no program started, as `ended` tells it.
fn reason_of(ended: &process::Output) -> String {
    let written = String::from_utf8(ended.stderr.clone()).unwrap();
    assert_eq!(ended.status.code(), Some(125), "{written}");
    let reason = written.strip_prefix("tenter: error: ");
    reason.expect("tenter-tent says who refuses").to_owned()
}

#[test]
fn a_tent_that_cannot_be_as_the_list_says_is_refused() {
    let project = Project::new("refused");
    let linked = project.around.join("linked");
    std::os::unix::fs::symlink(&project.folder, &linked).unwrap();
    fs::create_dir(project.folder.join("inner")).unwrap();
    let missing = project.around.join("missing");

    let with_places = |places: Value| {
        let mut list = project.list("echo started");
        list["places"] = places;
        list
    };
    let with_program = |name: &str, path: Value| {
        let mut list = project.list("");
        list["program"] = json!({"name": raw(name), "path": path, "arguments": []});
        list
    };
    let many_links = (0..3000).map(|number| link(format!("/{number:04}"), "a"));
    let cases = [
        (
            "a link on the way to a place",
            with_places(project.places(&[&linked.join("inner")])),
            USUAL_LIMITS,
            "there is a link on the way",
        ),
        (
            "a place that is missing",
            with_places(project.places(&[&missing])),
            USUAL_LIMITS,
            "missing cannot be opened: No such file",
        ),
        (
            "more arguments than bwrap takes",
            with_places(many_links.collect()),
            USUAL_LIMITS,
            "bwrap takes fewer than 9000",
        ),
        (
            "more open files than the hard limit",
            project.list("echo started"),
            "60:70",
            "than the hard limit of 70",
        ),
        (
            "a program that is missing",
            with_program("no-such\n", json!(null)),
            USUAL_LIMITS,
            r"the tent has no program no-such\x0a",
        ),
        (
            "a program that is no program",
            with_program("inner", raw("inner")),
            USUAL_LIMITS,
            "inner cannot be started in the tent: Permission denied",
        ),
        (
            "a tent that bwrap cannot make",
            with_places(json!([link("/tmp", "a")])),
            USUAL_LIMITS,
            "bwrap could not make the tent: bwrap: ",
        ),
    ];
    for (name, list, limits, want) in cases {
        let ended = project.tent(&list, limits).output().unwrap();
        let reason = reason_of(&ended);
        assert!(reason.contains(want), "{name}: {reason}");
        assert_eq!(ended.stdout, b"", "{name}");
    }
}

#[test]
fn a_tent_is_refused_when_the_program_was_replaced() {
    let project = Project::new("replaced");
    let own = project.around.join("tenter-tent");
    // A second name takes no writing, which would keep the file from being started meanwhile.
    fs::hard_link(TENTER_TENT, &own).unwrap();
    let list = project.around.join("pipe");
    let made = Command::new("mkfifo").arg(&list).status().unwrap();
    assert!(made.success());
    let make = |change: &dyn Fn(&Path)| {
        let tent = Command::new("setpriv")
            .args(["--pdeathsig", "KILL"])
            .arg(&own)
            .arg("make")
            .arg(&list)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .unwrap();
        // The pipe opens only once the program runs and waits for its list.
        let mut pipe = fs::File::options().write(true).open(&list).unwrap();
        change(&own);
        let content = project.list("echo started").to_string();
        pipe.write_all(content.as_bytes()).unwrap();
        drop(pipe);
        tent.wait_with_output().unwrap()
    };

    let unchanged = make(&|_| {});
    assert_eq!(unchanged.stdout, b"started\n", "{unchanged:?}");
    let replaced = make(&|own| {
        fs::remove_file(own).unwrap();
        fs::write(own, "another program").unwrap();
    });
    let want = "tenter-tent was replaced since this command started: run the command again\n";
    let reason = reason_of(&replaced);
    assert!(reason.ends_with(want), "{reason}");
}
