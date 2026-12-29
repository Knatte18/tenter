//! Starts camp daemons whose proxy is played by the test, and makes live tents for them to serve.
//! The folder of the camp is `camp`, beside the project.

// Each test file is built as a program of its own, and each uses a different part of these helpers.
#![allow(dead_code)]

use std::fmt::Display;
use std::fs::{self, File};
use std::io::{self, BufRead, BufReader, Read, Write};
use std::os::fd::AsRawFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;
use std::os::unix::net::UnixStream;
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdout, Command, ExitStatus, Stdio};
use std::time::Duration;

use rustix::event::{PollFd, PollFlags, Timespec, poll};
use rustix::fs::OFlags;
use rustix::process::{Pid, Signal, kill_process};
use serde_json::{Value, json};

use crate::lists::raw;
use crate::tents::{Project, TENTER_TENT};

const START: &str = include_str!("../../../examples/start-of-the-daemon.json");
const REQUEST: &str = include_str!("../../../examples/request-to-serve-a-tent.json");
const MESSAGES: &str = include_str!("../../../examples/messages-of-the-helpers.json");
const TENT_RECORD: &str = include_str!("../../../examples/record-of-a-tent.json");

/// The longest that a test waits for the daemon to say something.
const LONGEST: Duration = Duration::from_secs(60);

/// A proxy that passes on what the daemon and the test say to each other, through two pipes in the camp's folder.
/// It ends when both have closed their end. Only the shell itself holds the lock of the daemon.
/// It holds the pipe with the test's answers before it passes anything on to the test.
pub const RELAY: &str = r#"#!/bin/sh
printf '%s\n' "$$" "$@" >"$1/proxy-process"
exec 5<"$1/answers"
/bin/cat <&5 >&3 4>&- 5<&- &
/bin/cat <&3 >"$1/said" 4>&- 5<&-
wait
"#;

/// Returns the messages between the daemon and its proxy as both sides know them.
pub fn messages() -> Value {
    serde_json::from_str(MESSAGES).unwrap()
}

/// Returns how the daemon is started, and what it answers then, as both sides know it.
pub fn start_example() -> Value {
    serde_json::from_str(START).unwrap()
}

/// Returns a request to serve a tent and its answers as both sides know them.
pub fn request_example() -> Value {
    serde_json::from_str(REQUEST).unwrap()
}

/// Starts the program at the path as the daemon of the camp beside the project, with the variables handed over.
/// What it answers to the one who started it comes on its output. It is killed when the calling thread ends.
pub fn start_program(program: &Path, project: &Project, variables: &Value) -> Child {
    let script = r#"exec 3>&1 4<&0 </dev/null >/dev/null; exec setpriv --pdeathsig KILL "$@""#;
    let mut process = Command::new("sh")
        .args(["-c", script, "sh"])
        .arg(program)
        .arg(start_example()["arguments"][0].as_str().unwrap())
        .arg(project.around.join("camp"))
        .arg(project.around.join(".tenter"))
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .expect("sh starts");
    let mut input = process.stdin.take().unwrap();
    input.write_all(variables.to_string().as_bytes()).unwrap();
    process
}

/// A pipe that is read with a limit on each wait.
struct Said(File);

impl Read for Said {
    fn read(&mut self, buffer: &mut [u8]) -> io::Result<usize> {
        let mut polled = [PollFd::new(&self.0, PollFlags::IN)];
        let longest = Timespec::try_from(LONGEST).unwrap();
        assert_ne!(
            poll(&mut polled, Some(&longest))?,
            0,
            "the daemon says nothing"
        );
        self.0.read(buffer)
    }
}

/// The test's end of a proxy that passes everything on.
pub struct Proxy {
    said: BufReader<Said>,
    answers: File,
}

impl Proxy {
    /// Makes the pipes in the folder of the camp, before the proxy is started.
    fn new(camp: &Path) -> Self {
        let (said, answers) = (camp.join("said"), camp.join("answers"));
        let made = Command::new("mkfifo").arg(&said).arg(&answers).status();
        assert!(made.expect("mkfifo starts").success());
        // Neither may wait here for a proxy that the daemon may never start.
        let said = File::options()
            .read(true)
            .custom_flags(OFlags::NONBLOCK.bits().cast_signed())
            .open(said);
        let answers = File::options().read(true).write(true).open(answers);
        Self {
            said: BufReader::new(Said(said.unwrap())),
            answers: answers.unwrap(),
        }
    }

    /// Returns the next message of the daemon, and nothing once it sends no more.
    pub fn hear(&mut self) -> Option<Value> {
        let mut line = String::new();
        self.said.read_line(&mut line).unwrap();
        (!line.is_empty()).then(|| serde_json::from_str(&line).unwrap())
    }

    /// Hears a message of the kind given, and returns its tent in the form it has there.
    pub fn hear_of(&mut self, kind: &str) -> Value {
        let mut message = self.hear().expect("the daemon says something");
        assert_eq!(message["message"], kind, "{message}");
        message["tent"].take()
    }

    /// Says the message, which is one line.
    pub fn say(&mut self, message: impl Display) {
        writeln!(self.answers, "{message}").unwrap();
    }

    /// Says that the tent is served.
    pub fn say_served(&mut self, tent: Value) {
        self.say(json!({"message": "serves", "tent": tent, "refusal": null}));
    }
}

/// The released program as the daemon of the camp beside a project. It is killed when this is dropped.
pub struct Daemon<'a> {
    project: &'a Project,
    process: Child,
    answers: BufReader<ChildStdout>,
    /// `None` once the test has closed its end.
    proxy: Option<Proxy>,
}

impl<'a> Daemon<'a> {
    /// Starts the daemon, whose proxy is the shell script. Each project can have one.
    pub fn begin(project: &'a Project, variables: &Value, proxy_script: &str) -> Self {
        let camp = project.around.join("camp");
        fs::create_dir_all(&camp).unwrap();
        let programs = project.around.join("programs");
        fs::create_dir(&programs).unwrap();
        // The daemon starts the proxy that lies beside its own file.
        let program = programs.join("tenter-tent");
        fs::hard_link(TENTER_TENT, &program).unwrap();
        install_script(&programs.join("tenter-proxy"), proxy_script);
        let proxy = Proxy::new(&camp);
        let mut process = start_program(&program, project, variables);
        let answers = BufReader::new(process.stdout.take().unwrap());
        Self {
            project,
            process,
            answers,
            proxy: Some(proxy),
        }
    }

    /// Starts a daemon that serves, in a camp without tents, and whose proxy the test plays.
    pub fn start(project: &'a Project, variables: &Value) -> Self {
        let mut daemon = Self::begin(project, variables, RELAY);
        daemon.proxy().hear();
        daemon.proxy().say(&messages()["helper"]["ready"]);
        assert_eq!(daemon.answer(), start_example()["answers"]["serves"]);
        daemon
    }

    pub fn proxy(&mut self) -> &mut Proxy {
        self.proxy.as_mut().expect("the test plays the proxy")
    }

    /// Closes the test's end of the proxy, which then ends once the daemon has closed its own.
    pub fn close_proxy(&mut self) {
        self.proxy = None;
    }

    /// Returns what the daemon says to the one who started it.
    pub fn answer(&mut self) -> Value {
        let mut line = String::new();
        self.answers.read_line(&mut line).unwrap();
        serde_json::from_str(&line).unwrap()
    }

    /// Has the daemon serve the tent, which the proxy then does too.
    pub fn serve(&mut self, tent: &str) {
        let asked = ask_to_serve(self.project, 5, tent);
        let named = self.proxy().hear_of("serve");
        self.proxy().say_served(named);
        assert_eq!(
            answer_on(asked),
            Some(request_example()["answers"]["serves"].clone())
        );
    }

    pub fn number(&self) -> Pid {
        Pid::from_child(&self.process)
    }

    pub fn ask_to_end(&self) {
        kill_process(self.number(), Signal::TERM).unwrap();
    }

    /// Waits for the end of the daemon.
    pub fn wait(&mut self) -> ExitStatus {
        self.process.wait().unwrap()
    }
}

impl Drop for Daemon<'_> {
    fn drop(&mut self) {
        // Both fail only for a process that has been waited for.
        let _ = self.process.kill();
        let _ = self.process.wait();
    }
}

/// Writes the script as a program at the path.
pub fn install_script(path: &Path, script: &str) {
    // The kernel refuses to run a file that a process has open for writing.
    // So this process never has it open, since another test could start a program with it.
    let mut install = Command::new("install")
        .args(["-m", "755", "/dev/stdin"])
        .arg(path)
        .stdin(Stdio::piped())
        .spawn()
        .expect("install starts");
    let mut input = install.stdin.take().unwrap();
    input.write_all(script.as_bytes()).unwrap();
    drop(input);
    assert!(install.wait().unwrap().success());
}

/// A tent in the camp beside a project, which lives until this is dropped.
pub struct LiveTent {
    pub folder: PathBuf,
    maker: Child,
    _lock: File,
}

impl LiveTent {
    /// Makes the tent with the name, the finished list and the git outside that are given.
    pub fn new(project: &Project, name: &str, list: &Value, git: &Path) -> Self {
        let folder = project.around.join("camp/tents").join(name);
        fs::create_dir_all(folder.join("sockets")).unwrap();
        let maker = Command::new("setpriv")
            .args(["--pdeathsig", "KILL", "sleep", "600"])
            .spawn()
            .expect("setpriv starts");
        let mut record: Value = serde_json::from_str(TENT_RECORD).unwrap();
        record["process_id"] = json!(maker.id());
        record["git"] = raw(git.as_os_str().as_bytes());
        fs::write(folder.join("tent.json"), record.to_string()).unwrap();
        fs::write(folder.join("list"), list.to_string()).unwrap();
        let lock = File::create(folder.join("lock")).unwrap();
        lock.lock().unwrap();
        Self {
            folder,
            maker,
            _lock: lock,
        }
    }
}

impl Drop for LiveTent {
    fn drop(&mut self) {
        // Both fail only for a process that has been waited for.
        let _ = self.maker.kill();
        let _ = self.maker.wait();
    }
}

/// Connects to the socket with the name in the folder.
pub fn connect(folder: &Path, name: &str) -> io::Result<UnixStream> {
    // The path of a socket has a short limit, which the folder of the build can pass.
    let folder = File::open(folder)?;
    UnixStream::connect(format!("/proc/self/fd/{}/{name}", folder.as_raw_fd()))
}

/// Asks the daemon of the camp to serve the tent, in a request of the version, and returns where the answer comes.
pub fn ask_to_serve(project: &Project, version: u32, tent: &str) -> UnixStream {
    let mut connection = connect(&project.around.join("camp"), "socket").unwrap();
    connection.set_read_timeout(Some(LONGEST)).unwrap();
    writeln!(connection, "{}", json!({"version": version, "tent": tent})).unwrap();
    connection
}

/// Returns the answer that comes on the connection, and nothing when that is closed without one.
pub fn answer_on(mut connection: UnixStream) -> Option<Value> {
    let mut answer = String::new();
    connection.read_to_string(&mut answer).unwrap();
    (!answer.is_empty()).then(|| serde_json::from_str(&answer).unwrap())
}
