//! Makes tents whose first program stays beside the program, and reaches the program from outside:
//! through relays, and with signals.

mod lists;
mod tents;

use std::env;
use std::fs;
use std::io::{BufRead, BufReader, Read, Write};
use std::net::{Shutdown, TcpStream};
use std::os::linux::net::TcpStreamExt;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixListener;
use std::os::unix::process::CommandExt;
use std::path::Path;
use std::process::Stdio;
use std::thread;
use std::time::{Duration, Instant};

use rustix::process::{Pid, Signal, WaitOptions, kill_process, waitpid};
use serde_json::json;

use lists::raw;
use tents::{
    PART, Project, TENTER, USUAL_LIMITS, listen_in, own_program, reason_of, run_test_in_tent,
};

/// The port in the tent that leads to a server.
const SERVED: u16 = 28128;

/// The port in the tent whose socket is missing.
const NOT_SERVED: u16 = 28129;

/// Returns more bytes than the kernel holds for a connection, in an order where a lost or moved part shows.
fn many_bytes() -> Vec<u8> {
    (0..1_000_000_u32).flat_map(u32::to_le_bytes).collect()
}

/// Reads from the connection to its end.
fn read_all(mut from: impl Read) -> Vec<u8> {
    let mut read = Vec::new();
    from.read_to_end(&mut read).unwrap();
    read
}

/// How many requests are made on the kept connection.
const ROUNDS: usize = 20;

/// Connects to the port in the tent.
fn connect(port: u16) -> TcpStream {
    TcpStream::connect(("127.0.0.1", port)).unwrap()
}

/// Makes requests on one connection, each answered in two parts, and returns the shortest time that one took.
/// The second part of an answer is not sent before the first has arrived.
fn time_requests_on_a_kept_connection() -> Duration {
    let mut byte = [0];
    let mut kept = connect(SERVED);
    // The server takes the connections in turn, so the second is made when it has taken the first.
    kept.read_exact(&mut byte).unwrap();
    let mut tells = connect(SERVED);
    tells.set_nodelay(true).unwrap();
    let rounds = (0..ROUNDS).map(|_| {
        let start = Instant::now();
        // The kernel acknowledges at once now and then, which would hide that a part is held back.
        kept.set_quickack(false).unwrap();
        kept.write_all(b"?").unwrap();
        kept.read_exact(&mut byte).unwrap();
        tells.write_all(b"!").unwrap();
        kept.read_exact(&mut byte).unwrap();
        start.elapsed()
    });
    rounds.min().unwrap()
}

/// Answers the requests on a kept connection in two parts, the second when the first has arrived.
fn answer_in_two_parts(listener: &UnixListener) {
    let mut byte = [0];
    let (mut kept, _) = listener.accept().unwrap();
    kept.write_all(b"0").unwrap();
    let (mut tells, _) = listener.accept().unwrap();
    for _ in 0..ROUNDS {
        kept.read_exact(&mut byte).unwrap();
        kept.write_all(b"1").unwrap();
        tells.read_exact(&mut byte).unwrap();
        kept.write_all(b"2").unwrap();
    }
}

/// Talks to both ports, as the program in a tent.
fn talk_through_relays() {
    let mut asks_first = connect(SERVED);
    asks_first.write_all(&many_bytes()).unwrap();
    asks_first.shutdown(Shutdown::Write).unwrap();
    assert!(read_all(&asks_first) == many_bytes(), "the answer differs");

    let mut hears_first = connect(SERVED);
    assert_eq!(read_all(&hears_first), b"greeting");
    hears_first.write_all(b"after the end").unwrap();
    drop(hears_first);

    // A part that is held back comes some 40 ms late in every round, and a busy machine does not delay them all.
    let shortest = time_requests_on_a_kept_connection();
    assert!(shortest < Duration::from_millis(20), "{shortest:?}");

    let mut unanswered = connect(NOT_SERVED);
    unanswered.write_all(b"GET / HTTP/1.1\r\n\r\n").unwrap();
    let answer = String::from_utf8(read_all(&unanswered)).unwrap();
    assert!(answer.starts_with("HTTP/1.1 503 "), "{answer}");
    let advice = "Try again in a few seconds, and when that does not help, someone outside the tent must run tenter up";
    assert!(answer.contains(advice), "{answer}");

    // The relays end with this program, so it stays until the server has read what the second connection sent.
    assert_eq!(read_all(connect(SERVED)), b"all read");
}

#[test]
fn relays_carry_bytes_unchanged_and_each_side_ends_alone() {
    if env::var_os(PART).is_some() {
        return talk_through_relays();
    }
    let project = Project::new("relays");
    let sockets = project.around.join("sockets");
    fs::create_dir(&sockets).unwrap();
    let listener = listen_in(&sockets, "server");
    let server = thread::spawn(move || {
        let (mut echoes, _) = listener.accept().unwrap();
        let asked = read_all(&echoes);
        echoes.write_all(&asked).unwrap();
        drop(echoes);
        let (mut greets, _) = listener.accept().unwrap();
        greets.write_all(b"greeting").unwrap();
        greets.shutdown(Shutdown::Write).unwrap();
        let after_the_end = read_all(&greets);
        answer_in_two_parts(&listener);
        let (mut tells, _) = listener.accept().unwrap();
        tells.write_all(b"all read").unwrap();
        (asked, after_the_end)
    });

    let mut list = project.list("");
    list["finished"]["places"] = project.places(&[&own_program()]);
    list["socket_folder"] = raw(sockets.as_os_str().as_bytes());
    list["relays"] = json!([
        {"port": SERVED, "socket": raw("server")},
        {"port": NOT_SERVED, "socket": raw("missing")},
    ]);
    let test = "relays_carry_bytes_unchanged_and_each_side_ends_alone";
    run_test_in_tent(&mut list, test, "talk");
    let ended = project.tent(&list, USUAL_LIMITS).output().unwrap();
    assert_eq!(ended.status.code(), Some(0), "{ended:?}");
    let (asked, after_the_end) = server.join().unwrap();
    assert!(asked == many_bytes(), "the server got other bytes");
    assert_eq!(after_the_end, b"after the end");
}

#[test]
fn signals_reach_the_program_and_its_stops_come_out() {
    let project = Project::new("signals");
    // A shell cannot stop while it starts a command, so the sleep is started before the test sends the stop.
    let script = "trap 'exit 5' TERM; kill -TSTP $$; sleep 1000 & echo went on; wait";
    let mut tent = project
        .tent(&project.list(script), USUAL_LIMITS)
        // The kernel stops only a group that a process of another group in the session could continue.
        .process_group(0)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let process = Pid::from_child(&tent);
    let send = |signal| kill_process(process, signal).unwrap();
    let wait_for_stop = || {
        let (_, status) = waitpid(Some(process), WaitOptions::UNTRACED)
            .unwrap()
            .unwrap();
        assert!(status.stopped(), "{status:?}");
    };

    // The program stops itself, and tenter gets no signal.
    wait_for_stop();
    send(Signal::CONT);
    let mut line = String::new();
    let mut output = BufReader::new(tent.stdout.take().unwrap());
    output.read_line(&mut line).unwrap();
    assert_eq!(line, "went on\n");

    send(Signal::TSTP);
    wait_for_stop();
    send(Signal::CONT);
    send(Signal::TERM);
    assert_eq!(tent.wait().unwrap().code(), Some(5));

    let ended = project.tent_with_a_late_list(Path::new(TENTER), |waiting| {
        kill_process(Pid::from_child(waiting), Signal::TERM).unwrap();
    });
    let reason = reason_of(&ended);
    let want = "the program was not started, since a signal came first: SIGTERM\n";
    assert_eq!(reason, want);
    assert_eq!(ended.stdout, b"");
}
