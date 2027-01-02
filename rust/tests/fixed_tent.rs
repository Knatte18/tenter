//! Makes real tents from lists written by hand, and looks from outside at what the programs in them could do.

mod lists;
mod tents;

use std::env;
use std::fs;
use std::io::{self, BufRead, BufReader, Read, Write};
use std::iter;
use std::net::{TcpListener, TcpStream};
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{PermissionsExt, symlink};
use std::os::unix::net::UnixStream;
use std::os::unix::process::ExitStatusExt;
use std::path::Path;
use std::process::{self, Command, Stdio};
use std::thread;
use std::time::{Duration, Instant};

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::fs::{OFlags, fcntl_setfl};
use rustix::process::{Pid, PidfdFlags, Signal, kill_process, pidfd_open};
use serde_json::{Value, json};

use lists::{link, place, raw};
use tents::{
    PART, Project, TENTER, USUAL_LIMITS, listen_in, own_program, reason_of, run_test_in_tent,
};

/// How long a process gets to be gone after it was killed.
const PATIENCE: Timespec = Timespec {
    tv_sec: 30,
    tv_nsec: 0,
};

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
            "only variables from the list, and the folder with tenter",
            "echo \"$PATH$EDITOR$OUTSIDE\"",
            (0, "/usr/bin:/run/tenter/bin\n", ""),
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
        (
            "a question to a camp that does not answer",
            "tenter ask network nrk.no why",
            (
                125,
                "",
                "tenter: error: the camp does not answer: try again in a few seconds, \
                 and when that does not help, someone outside the tent must run tenter up\n",
            ),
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

/// Shows the files that tenter writes in a tent, and the links to the home folder and to the folders of the system.
/// It also writes in the home folder.
const SHOW_OWN: &str = r#"
cat /etc/passwd /etc/group /etc/hosts /etc/tenter
for file in /run/tenter/certificates.pem /etc/gitconfig /run/tenter/ignore; do test -e $file && cat $file; done
for link in "$1" /bin /sbin /lib /lib64; do readlink "$link"; done
echo written >"$1/file"
"#;

#[test]
fn a_tent_has_the_files_and_links_that_its_facts_ask_for() {
    let project = Project::new("facts");
    let (home, real_home) = (project.around.join("home"), project.around.join("real"));
    fs::create_dir(&real_home).unwrap();
    symlink("real", &home).unwrap();
    let mut list = project.list("");
    let home_bytes = home.as_os_str().as_bytes();
    list["user"] =
        json!({"name": raw("you"), "number": 1234, "group": 1235, "home": raw(home_bytes)});
    list["program"]["arguments"] = json!([raw("-c"), raw(SHOW_OWN), raw("sh"), raw(home_bytes)]);
    let outside = |path: &str| {
        let target = fs::read_link(path).ok();
        target.map_or_else(String::new, |target| format!("{}\n", target.display()))
    };
    let users = format!(
        "you:x:1234:1235::{}:/bin/sh\nyou:x:1235:\n127.0.0.1 localhost\n::1 localhost\n",
        home.display()
    );
    let other_links = ["/bin", "/lib", "/lib64"].map(outside);
    let [bin, lib, lib64] = &other_links;
    let of_the_system = format!("{bin}{}{lib}{lib64}", outside("/sbin"));

    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let said = String::from_utf8(ended.stdout).unwrap();
    assert_eq!(said, format!("{users}real\n{of_the_system}"));

    list["explanation"] = raw("a tent\n");
    list["certificates"] = raw("a certificate\n");
    list["git_settings"] = raw("[user]\n");
    list["git_ignored"] = raw("*.log\n");
    list["finished"]["places"] = project.places_with([link("/sbin", "elsewhere")]);
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    let said = String::from_utf8(ended.stdout).unwrap();
    let want =
        format!("{users}a tent\na certificate\n[user]\n*.log\nreal\n{bin}elsewhere\n{lib}{lib64}");
    assert_eq!(said, want, "a link of the list wins");
    let is_empty = fs::read_dir(&real_home).unwrap().next().is_none();
    assert!(is_empty, "the tent wrote in the real home folder");
}

#[test]
fn a_static_program_runs_in_a_tent_without_libraries() {
    if env::var_os(PART).is_some() {
        process::exit(9);
    }
    let project = Project::new("static");
    let mut list = project.list("");
    list["finished"]["places"] = json!([place(own_program().as_os_str().as_bytes(), "read")]);
    list["finished"]["start_folder"] = raw("/");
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
prlimit --core=1 true && echo raised >core-dumps
grep -q '^Max core file size  *0  *0 ' /proc/1/limits || echo kept >first-core-dumps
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
    // The socket is reached from the project by a relative path, which is short enough for a socket.
    let at_socket = listen_in(&readable, "socket");
    at_socket.set_nonblocking(true).unwrap();
    let at_address = TcpListener::bind("127.0.0.1:0").unwrap();
    at_address.set_nonblocking(true).unwrap();

    let attacker = own_program();
    let address = at_address.local_addr().unwrap().to_string();
    let own_process = process::id().to_string();
    let variables = [
        ("SECRET", secret.as_os_str()),
        ("READABLE", readable.as_os_str()),
        ("SOCKET", "../readable/socket".as_ref()),
        ("ATTACKER", attacker.as_os_str()),
        ("ADDRESS", address.as_ref()),
        ("OUTSIDE_PROCESS", own_process.as_ref()),
        ("TEST", "attacks_that_work_outside_fail_in_a_tent".as_ref()),
    ];
    let succeeded = || {
        let mut names: Vec<&str> = [
            "secret",
            "open-file",
            "process",
            "filter",
            "core-dumps",
            "first-core-dumps",
            "read-only",
        ]
        .into_iter()
        .filter(|name| fs::read(project.folder.join(name)).is_ok_and(|content| !content.is_empty()))
        .collect();
        names.extend(at_socket.accept().is_ok().then_some("socket"));
        names.extend(at_address.accept().is_ok().then_some("address"));
        names
    };

    let mut list = project.list(ATTACKS);
    list["finished"]["places"] = project.places(&[&attacker, &readable]);
    // A way out through one folder opens no socket anywhere else.
    let way_out = project.around.join("way-out");
    fs::create_dir(&way_out).unwrap();
    list["socket_folder"] = raw(way_out.as_os_str().as_bytes());
    list["finished"]["environment"] = variables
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
        "core-dumps",
        "first-core-dumps",
        "read-only",
        "socket",
        "address",
    ];
    assert_eq!(succeeded(), all, "{outside:?}");
}

/// Returns every process outside this one that has the path of the folder around the project in its arguments.
fn processes_of(project: &Project) -> Vec<OwnedFd> {
    let wanted = project.around.as_os_str().as_bytes();
    processes_where(|process| {
        let arguments = fs::read(process.join("cmdline")).unwrap_or_default();
        arguments
            .windows(wanted.len())
            .any(|window| window == wanted)
    })
}

/// Returns every process of the session with the number.
fn processes_in_session(session: &str) -> Vec<OwnedFd> {
    processes_where(|process| {
        let about = fs::read_to_string(process.join("stat")).unwrap_or_default();
        let after_name = about.rsplit(") ").next().unwrap_or_default();
        after_name.split(' ').nth(3) == Some(session)
    })
}

/// Returns every process whose folder in `/proc` is one that `is_wanted` holds for.
fn processes_where(is_wanted: impl Fn(&Path) -> bool) -> Vec<OwnedFd> {
    let entries = fs::read_dir("/proc").expect("/proc can be read");
    entries
        .filter_map(|entry| {
            let folder = entry.ok()?.path();
            let number = folder.file_name()?.to_str()?.parse().ok()?;
            // The process is held before it is looked at, so that another one cannot get its number.
            let held = pidfd_open(Pid::from_raw(number)?, PidfdFlags::empty()).ok()?;
            is_wanted(&folder).then_some(held)
        })
        .collect()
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
        let processes = processes_of(&project);
        assert!(processes.len() >= 3, "the tent's processes are not found");
        (started, processes)
    };

    let (mut tent, _) = begin(project.tent(&list, USUAL_LIMITS));
    drop(tent.stdin.take());
    assert_eq!(tent.wait().unwrap().code(), Some(0));
    assert!(processes_of(&project).is_empty(), "a process is left");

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

    check_that_a_tent_ends_with_its_bwrap(&project);
}

/// Has `bwrap` killed while it makes a tent, and checks that the start is refused and leaves no process.
fn check_that_a_tent_ends_with_its_bwrap(project: &Project) {
    let told = project.around.join("bwrap-number");
    let ran = project.folder.join("ran");
    let tell = format!("echo $$ >'{}'", told.display());
    // The first one is always gone before the processes of the tent can ask the kernel to end with it.
    let killed = format!("{tell}; /usr/bin/bwrap \"$@\" & kill -KILL $$");
    let killed = project.stand_in_for_bwrap("killed", &killed);
    let real = project.stand_in_for_bwrap("real", &format!("{tell}; exec /usr/bin/bwrap \"$@\""));
    let rounds = iter::once((&killed, false)).chain(iter::repeat_n((&real, true), 5));
    for (bwrap, is_killed_here) in rounds {
        let mut list = project.list("echo ran >ran; read -r line");
        list["bwrap"] = bwrap.clone();
        let mut maker = project.tent(&list, USUAL_LIMITS);
        let maker = maker
            .stdin(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .unwrap();
        let number = wait_for_bwrap(&told, is_killed_here);
        if is_killed_here {
            let process = Pid::from_raw(number.parse().unwrap()).unwrap();
            kill_process(process, Signal::KILL).unwrap();
        }
        // This also ends the input, so a program that runs all the same ends by itself.
        let ended = maker.wait_with_output().unwrap();
        let is_refused = ended.status.code() == Some(125);
        // The kill here can come so late that the program runs, and then ends that.
        let is_late = is_killed_here && ended.status.code() == Some(137);
        assert!(is_refused || is_late, "{ended:?}");
        // A kill here between the start message and its answer refuses a program that has run.
        assert!(
            is_killed_here || !ran.exists(),
            "the program ran: {ended:?}"
        );
        wait_until_gone(&processes_in_session(&number));
        fs::remove_file(&told).unwrap();
        if ran.exists() {
            fs::remove_file(&ran).unwrap();
        }
    }
}

/// Returns the number of the process that writes it in the file, once it is there and,
/// when `is_awaited` holds, that process has become `bwrap`.
fn wait_for_bwrap(told: &Path, is_awaited: bool) -> String {
    let deadline = Instant::now() + Duration::from_secs(30);
    loop {
        let written = fs::read_to_string(told).unwrap_or_default();
        if let Some(number) = written.strip_suffix('\n') {
            let name = fs::read(format!("/proc/{number}/comm")).unwrap_or_default();
            if !is_awaited || name == b"bwrap\n" {
                return number.to_owned();
            }
        }
        assert!(Instant::now() < deadline, "no bwrap came");
        thread::yield_now();
    }
}

/// Returns the numbers of all processes that the one with the number has started, and of those that they have.
fn processes_below(process: u32) -> Vec<u32> {
    let threads = fs::read_dir(format!("/proc/{process}/task")).unwrap();
    let started = threads.flat_map(|thread| {
        let children = fs::read_to_string(thread.unwrap().path().join("children")).unwrap();
        let numbers = children.split_whitespace();
        numbers
            .map(|number| number.parse().unwrap())
            .collect::<Vec<u32>>()
    });
    started
        .flat_map(|child| iter::once(child).chain(processes_below(child)))
        .collect()
}

/// Returns the processes below the one with the number, once the first program of its tent is among them.
fn wait_for_first_program(maker: u32) -> Vec<OwnedFd> {
    let deadline = Instant::now() + Duration::from_secs(30);
    loop {
        let below = processes_below(maker);
        // `bwrap` has another name than the file that it becomes in the tent.
        // A child of the maker has the maker's name and arguments until it becomes `bwrap`.
        let is_there = below.iter().any(|process| {
            let read = |file: &str| fs::read(format!("/proc/{process}/{file}")).unwrap_or_default();
            let arguments = read("cmdline");
            let mut arguments = arguments.split(|&byte| byte == 0);
            read("comm") == b"tenter\n" && arguments.all(|one| one != b"make")
        });
        if is_there {
            let held = below.into_iter().map(|process| {
                let process = Pid::from_raw(process.try_into().unwrap()).unwrap();
                pidfd_open(process, PidfdFlags::empty()).unwrap()
            });
            return held.collect();
        }
        assert!(Instant::now() < deadline, "no first program came");
        thread::sleep(Duration::from_millis(5));
    }
}

#[test]
fn a_maker_that_is_killed_before_the_start_leaves_nothing_and_the_program_never_ran() {
    let project = Project::new("killed-early");
    let told = project.around.join("first-process");
    let unfinished = project.around.join("first-process.new");
    let ran = project.folder.join("ran");
    let mut list = project.list("echo ran >ran");
    list["first_process_file"] = raw(told.as_os_str().as_bytes());
    // The maker writes this file when the tent is made, and sends the start message after that.
    // A pipe in its place holds the maker in between, until somebody reads.
    let begin = || {
        let made = Command::new("mkfifo").arg(&unfinished).status();
        assert!(made.expect("mkfifo starts").success());
        let mut maker = project.tent(&list, USUAL_LIMITS);
        let maker = maker.stdin(Stdio::null()).spawn().unwrap();
        let processes = wait_for_first_program(maker.id());
        (maker, processes)
    };

    let (mut maker, processes) = begin();
    // Both processes of `bwrap` live beside the first program.
    assert!(processes.len() >= 3, "the tent's processes are not found");
    maker.kill().unwrap();
    assert_eq!(maker.wait().unwrap().signal(), Some(9));
    wait_until_gone(&processes);
    assert!(!ran.exists(), "the program ran");
    fs::remove_file(&unfinished).unwrap();

    // The same tent starts its program when its maker lives.
    let (mut maker, _) = begin();
    assert!(!ran.exists(), "the program ran before the start");
    assert!(!fs::read(&unfinished).unwrap().is_empty());
    assert_eq!(maker.wait().unwrap().code(), Some(0));
    assert!(ran.exists());
}

#[test]
fn a_tent_that_cannot_be_as_the_list_says_is_refused() {
    let project = Project::new("refused");
    let linked = project.around.join("linked");
    symlink(&project.folder, &linked).unwrap();
    fs::create_dir(project.folder.join("inner")).unwrap();
    let unmarked = project.folder.join("unmarked");
    fs::write(&unmarked, "echo started\n").unwrap();
    fs::set_permissions(&unmarked, fs::Permissions::from_mode(0o755)).unwrap();
    let missing = project.around.join("missing");

    let with_places = |places: Value| {
        let mut list = project.list("echo started");
        list["finished"]["places"] = places;
        list
    };
    let with_program = |name: &str, path: Value| {
        let mut list = project.list("");
        list["program"] = json!({"name": raw(name), "path": path, "arguments": []});
        list
    };
    let mut with_a_home_that_is_no_folder = project.list("echo started");
    with_a_home_that_is_no_folder["user"]["home"] = raw("/dev/null");
    let many_links = (0..3000).map(|number| link(format!("/many\n/{number:04}"), "a"));
    let many_links = many_links.chain([link("/one/link", "a")]);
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
            "a home folder that is something else",
            with_a_home_that_is_no_folder,
            USUAL_LIMITS,
            "the home folder /dev/null cannot be used",
        ),
        (
            "more arguments than bwrap takes",
            with_places(many_links.collect()),
            USUAL_LIMITS,
            r"the tent has 3001 places, which is more than bwrap can take, and 3000 of them lie in /many\x0a:",
        ),
        (
            "more open files than the hard limit",
            project.list("echo started"),
            "60:70",
            "the hard limit is 70",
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
            "a script that does not say what runs it",
            with_program("unmarked", raw("unmarked")),
            USUAL_LIMITS,
            "unmarked cannot be started in the tent: Exec format error",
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
    let own = project.around.join("tenter");
    // A second name takes no writing, which would keep the file from being started meanwhile.
    fs::hard_link(TENTER, &own).unwrap();
    let unchanged = project.tent_with_a_late_list(&own, |_| {});
    assert_eq!(unchanged.stdout, b"started\n", "{unchanged:?}");
    let replaced = project.tent_with_a_late_list(&own, |_| {
        fs::remove_file(&own).unwrap();
        fs::write(&own, "another program").unwrap();
    });
    let want = "tenter was replaced since this command started: run the command again\n";
    let reason = reason_of(&replaced);
    assert!(reason.ends_with(want), "{reason}");
}
