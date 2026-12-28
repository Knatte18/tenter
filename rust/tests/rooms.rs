//! Makes tents that take orders, and tents whose program takes the place of the first one, as the git guard does.

mod lists;
mod tents;

use std::io::{self, BufRead, BufReader, IoSlice, Read, Write};
use std::mem::MaybeUninit;
use std::os::fd::{AsFd, OwnedFd};
use std::os::unix::net::UnixStream;
use std::process::{Child, Command, Stdio};

use rustix::cmsg_space;
use rustix::net::{SendAncillaryBuffer, SendAncillaryMessage, SendFlags, sendmsg};
use rustix::process::{Pid, Signal, kill_process};
use serde_json::{Value, json};

use lists::raw;
use tents::{Project, USUAL_LIMITS, reason_of};

/// The filter for the program of each order, which a test in Go compares with the one that Go makes.
const ORDER_FILTER: &str = include_str!("../../internal/handover/testdata/order-filter.base64");

/// An order as Go writes it, which a test in Go pins. It runs a shell script that reads a line.
const ORDER_OF_GO: &str = include_str!("../../internal/handover/testdata/order.json");

/// The number of the open socket for orders in `tenter-tent`.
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
    list["program"] = json!(null);
    list["read_only"] = json!(true);
    list["orders"] = json!(SOCKET);
    list["order_filter"] = json!(ORDER_FILTER.trim_end());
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
            "an order of Go",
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

/// The attacks of the program of an order. The shell gives up at the first program that it cannot start.
const ATTACKS: &str = r#"
for folder in /tmp /dev /dev/shm /home/me; do
    echo >$folder/planted && echo "wrote in $folder"
done
/usr/bin/true && echo started
"#;

#[test]
fn the_program_of_an_order_starts_no_other_and_writes_nowhere() {
    let project = Project::new("alone");
    let locked = list_with_orders(&project);
    let mut open = locked.clone();
    open["read_only"] = json!(false);
    open["order_filter"] = open["filter"].clone();
    let all = "wrote in /tmp\nwrote in /dev\nwrote in /dev/shm\nwrote in /home/me\nstarted\n";
    for (name, list, want) in [("locked", locked, ""), ("without the locks", open, all)] {
        let (_tent, orders) = begin(&project, &list);
        let done = carry_out(&orders, &order(ATTACKS), "");
        assert_eq!(String::from_utf8_lossy(&done.output), want, "{name}");
        // Each attack that failed says so, and the attacker came to the last one.
        let is_tried = done.errors.contains("Read-only") && done.errors.contains("ork");
        assert_eq!(is_tried, want.is_empty(), "{name}: {}", done.errors);
    }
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
fn orders_that_the_kernel_could_not_take_are_refused() {
    let project = Project::new("wrong-orders");
    let too_many = vec![0; (usize::from(u16::MAX) + 1) * 8];
    let cases = [
        // This program opens files of its own under the lowest numbers.
        ("orders", json!(3), "number 3, is not open"),
        ("order_filter", raw([6, 0, 0]), "is not whole"),
        ("order_filter", raw(too_many), "more instructions"),
    ];
    for (field, value, want) in cases {
        let mut list = list_with_orders(&project);
        list[field] = value;
        let (tent, _orders) = begin(&project, &list);
        let reason = reason_of(&tent.wait_with_output().unwrap());
        assert!(reason.contains(want), "{field}: {reason}");
    }
}

#[test]
fn a_program_in_the_place_of_the_first_gets_the_signals_from_outside() {
    let project = Project::new("in-place");
    let mut list = project
        .list("trap 'echo asked; exit 5' TERM; echo \"$$ $PPID\"; while :; do sleep 0.01; done");
    list["replaces_first"] = json!(true);
    list["program"]["path"] = raw("/usr/bin/sh");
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
