//! Makes tents that take orders, and tents whose program takes the place of the first one, as the git doorman does.

mod lists;
mod tents;

use std::fs;
use std::io::{self, BufRead, BufReader, IoSlice, Read, Write};
use std::mem::MaybeUninit;
use std::os::fd::{AsFd, OwnedFd};
use std::os::unix::net::UnixStream;
use std::process::{Child, Command, Stdio};

use landlock::{AccessFs, CompatLevel, Compatible, Ruleset, RulesetAttr};
use rustix::cmsg_space;
use rustix::net::{SendAncillaryBuffer, SendAncillaryMessage, SendFlags, sendmsg};
use rustix::process::{Pid, Signal, kill_process};
use serde_json::{Value, json};

use lists::raw;
use tents::{Project, USUAL_LIMITS};

/// An order written out by hand. It runs a shell script that reads a line, and has a variable that is not UTF-8.
const ORDER_OF_GO: &str = concat!(
    r#"{"path":"L3Vzci9iaW4vc2g=","arguments":["c2g=","LWM=","#,
    r#""cmVhZCAtciBsaW5lOyBlY2hvICIkbGluZSAkVkFMVUUgJFBXRCI7IGVjaG8gZXJyID4mMjsgZXhpdCA3"],"#,
    r#""environment":[{"name":"VkFMVUU=","value":"Yf8="}],"folder":"L3Vzcg=="}"#,
    "\n"
);

/// The number of the open socket for orders in `tenter`.
const SOCKET: u32 = 8;

/// A shell script that opens its input as `SOCKET`, and becomes the command in its arguments.
const WITH_ORDERS: &str = r#"exec 8<&0 </dev/null; exec "$@""#;

/// What three pipes and the socket gave after an order.
#[derive(Debug, PartialEq)]
struct Done {
    answer: String,
    output: Vec<u8>,
    errors: String,
}

/// Returns the list of a tent that takes orders, and where nothing can be written outside the project.
fn list_with_orders(project: &Project) -> Value {
    let mut list = project.list("");
    list["kind"] = json!("room-for-questions");
    list["program"] = json!(null);
    list["orders"] = json!(SOCKET);
    list
}

/// Returns the list of a room where a shell script takes the place of the first program.
fn list_for_a_command(project: &Project, script: &str) -> Value {
    let mut list = project.list(script);
    list["kind"] = json!("room-for-the-command");
    list["program"]["path"] = raw("/usr/bin/sh");
    list
}

/// Starts the tent of the list, and returns it with the socket that it takes orders from.
fn begin(project: &Project, list: &Value) -> (Child, UnixStream) {
    let (ours, theirs) = UnixStream::pair().unwrap();
    let tent = project.tent(list, USUAL_LIMITS);
    let started = Command::new("sh")
        .args(["-c", WITH_ORDERS, "sh"])
        .arg(tent.get_program())
        .args(tent.get_args())
        .stdin(OwnedFd::from(theirs))
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    (started, ours)
}

/// Returns the order to run a shell script.
fn order(script: &str) -> String {
    let order = json!({
        "path": raw("/usr/bin/sh"),
        "arguments": [raw("sh"), raw("-c"), raw(script)],
        "environment": [],
        "folder": raw("/"),
    });
    format!("{order}\n")
}

/// Sends the line with the files beside it.
fn send(orders: &UnixStream, line: &str, files: &[OwnedFd]) {
    let files: Vec<_> = files.iter().map(AsFd::as_fd).collect();
    let mut space = [MaybeUninit::uninit(); cmsg_space!(ScmRights(3))];
    let mut beside = SendAncillaryBuffer::new(&mut space);
    if !files.is_empty() {
        assert!(beside.push(SendAncillaryMessage::ScmRights(&files)));
    }
    let parts = [IoSlice::new(line.as_bytes())];
    let sent = sendmsg(orders, &parts, &mut beside, SendFlags::NOSIGNAL).unwrap();
    assert_eq!(sent, line.len());
}

/// Gives the order in the line, with the input for its program, and returns what came of it.
fn carry_out(orders: &UnixStream, line: &str, input: &str) -> Done {
    let (their_input, mut to) = io::pipe().unwrap();
    let (mut output, their_output) = io::pipe().unwrap();
    let (mut errors, their_errors) = io::pipe().unwrap();
    let theirs = [their_input.into(), their_output.into(), their_errors.into()];
    send(orders, line, &theirs);
    drop(theirs);
    // A program that never ran reads nothing.
    let _ = to.write_all(input.as_bytes());
    drop(to);
    let mut done = Done {
        answer: String::new(),
        output: Vec::new(),
        errors: String::new(),
    };
    output.read_to_end(&mut done.output).unwrap();
    errors.read_to_string(&mut done.errors).unwrap();
    BufReader::new(orders).read_line(&mut done.answer).unwrap();
    done
}

#[test]
fn a_tent_carries_out_one_order_after_the_other_until_the_socket_is_closed() {
    let project = Project::new("orders");
    let (tent, orders) = begin(&project, &list_with_orders(&project));
    let missing = order("").replace(
        raw("/usr/bin/sh").as_str().unwrap(),
        raw("/usr/no-such").as_str().unwrap(),
    );
    let long = "x".repeat(20_000);
    let cases = [
        (
            "an order with a variable and a folder",
            ORDER_OF_GO.to_owned(),
            (
                r#"{"exit_code":7,"error_number":null}"#,
                b"hello a\xff /usr\n".to_vec(),
                "err\n",
            ),
        ),
        (
            "a program that is missing",
            missing,
            (r#"{"exit_code":null,"error_number":2}"#, vec![], ""),
        ),
        (
            "the soft limit from outside, and no variable from there",
            order("ulimit -Sn; echo \"$HOME\""),
            (
                r#"{"exit_code":0,"error_number":null}"#,
                b"300\n\n".to_vec(),
                "",
            ),
        ),
        (
            "an order that takes more than one reading",
            order(&format!("echo {long}")),
            (
                r#"{"exit_code":0,"error_number":null}"#,
                format!("{long}\n").into_bytes(),
                "",
            ),
        ),
    ];
    for (name, line, (answer, output, errors)) in cases {
        let want = Done {
            answer: format!("{answer}\n"),
            output,
            errors: errors.to_owned(),
        };
        assert_eq!(carry_out(&orders, &line, "hello\n"), want, "{name}");
    }
    drop(orders);
    let ended = tent.wait_with_output().unwrap();
    let got = (ended.status.code(), &*ended.stdout, &*ended.stderr);
    assert_eq!(got, (Some(0), &b""[..], &b""[..]));
}

/// The attacks of a program in a room. The shell gives up at the first program that it cannot start.
const ATTACKS: &str = r#"
for folder in /tmp /dev /dev/shm /home/me; do
    echo >$folder/planted && echo "wrote in $folder"
done
/usr/bin/true && echo started
"#;

#[test]
fn each_kind_of_room_keeps_its_program_from_what_works_in_a_tent() {
    let project = Project::new("alone");
    let (_tent, orders) = begin(&project, &list_with_orders(&project));
    let done = carry_out(&orders, &order(ATTACKS), "");
    assert_eq!(String::from_utf8_lossy(&done.output), "");
    // Each attack that failed says so, and the attacker came to the last one.
    let is_tried = done.errors.contains("Read-only") && done.errors.contains("ork");
    assert!(is_tried, "{}", done.errors);

    let written = "wrote in /tmp\nwrote in /dev\nwrote in /dev/shm\nwrote in /home/me\n";
    let cases = [
        (
            "the room for the command",
            list_for_a_command(&project, ATTACKS),
            written.to_owned(),
        ),
        (
            "a tent",
            project.list(ATTACKS),
            format!("{written}started\n"),
        ),
    ];
    for (name, list, want) in cases {
        let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
        let said = String::from_utf8_lossy(&ended.stdout);
        assert_eq!(said, want, "{name}: {ended:?}");
    }
}

/// The steps of a filter that has a process believe that it has hidden its memory, and leaves every other call
/// to the steps after them. Each is a code, two jumps and a value.
const NOTHING_IS_HIDDEN: [(u16, u8, u8, u32); 5] = [
    (0x20, 0, 0, 0),           // the number of the call
    (0x15, 0, 3, 157),         // prctl
    (0x20, 0, 0, 16),          // its first argument
    (0x15, 0, 1, 4),           // PR_SET_DUMPABLE
    (0x06, 0, 0, 0x0005_0000), // the answer 0, without the call
];

/// Becomes `bwrap`, once the filter that it gets begins with the steps in the file `steps` beside the script.
/// Its first two arguments are `--args` and the number of the open file with the others.
const WITH_MORE_STEPS: &str = r#"
filter=$(/usr/bin/tr '\000' '\n' <"/proc/self/fd/$2" | /usr/bin/sed -n '/^--seccomp$/{n;p;}')
folder=${0%/*}
/usr/bin/cat "$folder/steps" "/proc/self/fd/$filter" >"$folder/both"
/usr/bin/cat "$folder/both" >"/proc/self/fd/$filter"
exec /usr/bin/bwrap "$@"
"#;

/// Says whether the process that started the shell lets others of its user read it, and writes a part of its memory.
const READ_THE_STARTER: &str = r#"
[ -O "/proc/$PPID/auxv" ] && echo readable
exec /usr/bin/cat "/proc/$PPID/auxv"
"#;

#[test]
fn no_program_of_an_order_reads_the_memory_of_another_process_in_the_room() {
    let project = Project::new("alone-in-memory");
    let steps = NOTHING_IS_HIDDEN
        .iter()
        .flat_map(|&(code, yes, no, value)| {
            let [code_0, code_1] = code.to_ne_bytes();
            let [value_0, value_1, value_2, value_3] = value.to_ne_bytes();
            [code_0, code_1, yes, no, value_0, value_1, value_2, value_3]
        });
    fs::write(project.around.join("steps"), steps.collect::<Vec<u8>>()).unwrap();
    let mut list = list_with_orders(&project);
    // The first program is the only other one that runs under the same lock on sockets, and it hides its memory.
    list["bwrap"] = project.stand_in_for_bwrap("bwrap", WITH_MORE_STEPS);
    let (_tent, orders) = begin(&project, &list);
    let done = carry_out(&orders, &order(READ_THE_STARTER), "");
    let memory = done.output.strip_prefix(b"readable\n");
    let memory = memory.unwrap_or_else(|| panic!("the first program is hidden: {done:?}"));
    let has_landlock = Ruleset::default()
        .set_compatibility(CompatLevel::HardRequirement)
        .handle_access(AccessFs::Execute)
        .is_ok();
    // Nothing but Landlock stands in the way.
    assert_eq!(memory.is_empty(), has_landlock, "{done:?}");
    assert_eq!(
        done.errors.contains("Permission denied"),
        has_landlock,
        "{done:?}"
    );

    // The same attack succeeds outside, where this process is the one that started the shell.
    let outside = Command::new("/usr/bin/sh")
        .args(["-c", READ_THE_STARTER])
        .output()
        .unwrap();
    let memory = outside.stdout.strip_prefix(b"readable\n");
    assert!(
        memory.is_some_and(|memory| !memory.is_empty()),
        "{outside:?}"
    );
}

#[test]
fn what_is_no_order_ends_the_tent_without_an_answer() {
    let project = Project::new("no-order");
    let list = list_with_orders(&project);
    let right = order("echo started");
    let fields: Value = serde_json::from_str(&right).unwrap();
    let in_order = ["path", "arguments", "environment", "folder"].map(|field| &fields[field]);
    let variable = json!([raw("NAME"), raw("value")]);
    let cases = [
        (
            "an order written as an array",
            format!("{}\n", json!(in_order)),
            3,
        ),
        (
            "a variable written as an array",
            right.replacen(
                r#""environment":[]"#,
                &format!(r#""environment":[{variable}]"#),
                1,
            ),
            3,
        ),
        (
            "an unknown field",
            right.replacen('{', r#"{"new":1,"#, 1),
            3,
        ),
        (
            "a missing field",
            right.replacen(r#""environment":[],"#, "", 1),
            3,
        ),
        (
            "a field that comes twice",
            right.replacen('{', r#"{"environment":[],"#, 1),
            3,
        ),
        ("two orders at once", right.repeat(2), 3),
        ("a file too few", right.clone(), 2),
        ("no files", right, 0),
    ];
    for (name, line, count) in cases {
        let (tent, orders) = begin(&project, &list);
        let (mut output, theirs) = io::pipe().unwrap();
        let files: Vec<OwnedFd> = (0..count)
            .map(|_| theirs.try_clone().unwrap().into())
            .collect();
        drop(theirs);
        send(&orders, &line, &files);
        drop(files);
        let mut written = String::new();
        output.read_to_string(&mut written).unwrap();
        assert_eq!(written, "", "{name}");
        // The socket can also end with an error, when the tent has left something unread.
        let mut answer = String::new();
        let _ = BufReader::new(&orders).read_line(&mut answer);
        assert_eq!(answer, "", "{name}");
        let ended = tent.wait_with_output().unwrap();
        assert_eq!(ended.status.code(), Some(1), "{name}: {ended:?}");
    }
}

#[test]
fn a_program_in_the_place_of_the_first_gets_the_signals_from_outside() {
    let project = Project::new("in-place");
    // The script cannot start a program that waits.
    let script = "trap 'echo asked; exit 5' TERM; echo \"$$ $PPID\"; while :; do :; done";
    let list = list_for_a_command(&project, script);
    let mut tent = project
        .tent(&list, USUAL_LIMITS)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let mut output = BufReader::new(tent.stdout.take().unwrap());
    let mut line = String::new();
    output.read_line(&mut line).unwrap();
    // Its parent is the first process, so no other program is left beside it.
    assert_eq!(line, "2 1\n");
    kill_process(Pid::from_child(&tent), Signal::TERM).unwrap();
    let mut rest = String::new();
    output.read_to_string(&mut rest).unwrap();
    assert_eq!((&*rest, tent.wait().unwrap().code()), ("asked\n", Some(5)));
}
