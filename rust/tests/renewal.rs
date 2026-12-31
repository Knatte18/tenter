//! Tests when and how a login is renewed for the live tents of a camp, and the forms and files that this reads.

mod lists;
mod tents;

use std::fs::{self, File, Permissions};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{PermissionsExt, symlink};
use std::os::unix::process::ExitStatusExt;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use rustix::process::{Pid, Signal};
use serde_json::{Value, json};

use lists::raw;
use tenter::camp::process::{signal_started, start_time};
use tenter::decide::renewal::{Unfit, Writer, check_program};
use tenter::finished::{List, UnreadForm, read_settled};
use tenter::login::timing::{Key, Outcome, Timing};
use tenter::login::{LoginFile, Unusable};
use tents::{Project, TENTER};

const LIST: &str = include_str!("kept/finished-list.json");
const SETTLED: &str = include_str!("kept/settled-logins.json");
const LOGIN_FILES: &str = include_str!("../../examples/login-files.json");
const ENDS: &str = include_str!("../../examples/ends-of-keys.json");
const TENT_RECORD: &str = include_str!("kept/record-of-a-tent.json");
const CAMP_RECORD: &str = include_str!("kept/record-of-a-camp.json");

/// The record of a tent that v1.1.0 made.
const OLD_RECORD: &str = include_str!("../../examples/v1.1.0/tent.json");

/// The content of a login file whose key ends in many years.
const RENEWED: &str = r#"{"key":{"end":4102444800}}"#;

/// A project with a camp in a runtime folder of its own, and with a login file.
struct Machine {
    project: Project,
    camp: PathBuf,
    /// Each is the lock of a tent that is live as long as this is there.
    locks: Vec<File>,
}

impl Machine {
    /// Makes a camp without tents, whose settled login is renewed by `renewer right`. The key in the file has ended.
    /// No two tests may give the same name.
    fn new(name: &str) -> Self {
        let project = Project::new(name);
        let camp = project.folder.join("run/tenter/shop");
        fs::create_dir_all(camp.join("tents")).unwrap();
        fs::write(camp.join("camp.json"), CAMP_RECORD).unwrap();
        let machine = Self {
            project,
            camp,
            locks: Vec::new(),
        };
        let settled = json!({"version": 2, "logins": [written("right")]});
        fs::write(machine.camp.join("logins"), settled.to_string()).unwrap();
        machine.end_key();
        machine
    }

    /// Returns the path in the project.
    fn at(&self, path: &str) -> PathBuf {
        self.project.folder.join(path)
    }

    /// Writes the login file with a key that has ended.
    fn end_key(&self) {
        fs::write(self.at("login.json"), r#"{"key":{"end":1}}"#).unwrap();
    }

    /// Makes a program of the lines of a shell script. The variable `HERE` in it holds the folder of the project.
    fn write_program(&self, path: &str, script: &str) {
        let file = self.at(path);
        fs::create_dir_all(file.parent().unwrap()).unwrap();
        let here = self.project.folder.display();
        fs::write(&file, format!("#!/bin/sh\nHERE='{here}'\n{script}\n")).unwrap();
        fs::set_permissions(&file, Permissions::from_mode(0o755)).unwrap();
    }

    /// Returns the list of a tent whose login is renewed by the program `renewer` with one argument.
    /// Its agent can write in the folder `agent`, which comes first in `PATH`.
    fn list(&self, argument: &str) -> Value {
        let mut list: Value = serde_json::from_str(LIST).unwrap();
        let mut entry = list["entries"][2].clone();
        entry["host"] = raw("api.example.com");
        entry["login"]["file"] = raw(self.at("login.json").as_os_str().as_bytes());
        entry["login"]["expires"] = json!([raw("key"), raw("end")]);
        entry["login"]["renew"] = json!([raw("renewer"), raw(argument)]);
        entry["login"]["renew_environment"] = json!([{"name": raw("MODE"), "value": raw(b"\xff")}]);
        list["entries"] = json!([entry]);
        list["logins"] = json!([written(argument)]);
        list["home"] = raw("/home/me");
        let path = [self.at("agent"), self.at("tools"), "/usr/bin".into()];
        let path = path.map(|folder| folder.into_os_string().into_string().unwrap());
        list["outside_path"] = raw(path.join(":"));
        let mut open = lists::place(self.at("agent").as_os_str().as_bytes(), "write");
        open["decider"] = json!({"file": raw("policy.yaml"), "line": 3});
        list["widest"] = json!([open]);
        list
    }

    /// Makes a live tent with the record and the list. The folder of each tent has a name of its own.
    fn add_tent(&mut self, record: &str, list: &str) -> PathBuf {
        let folder = self.camp.join(format!("tents/{}", self.locks.len()));
        fs::create_dir(&folder).unwrap();
        fs::write(folder.join("tent.json"), record).unwrap();
        fs::write(folder.join("list"), list).unwrap();
        let lock = File::create(folder.join("lock")).unwrap();
        lock.lock().unwrap();
        self.locks.push(lock);
        folder
    }

    /// Has the login file renewed, and returns the answer.
    fn renew(&self) -> Value {
        let asked = Command::new(TENTER)
            .arg("renew-a-login")
            .arg(&self.camp)
            .arg(self.at("login.json"))
            .args(["key", "end"])
            .env("FROM_OUTSIDE", "x")
            // The renew command must not get this pipe, nor those that the output goes into.
            .stdin(Stdio::piped())
            .output()
            .unwrap();
        assert!(asked.status.success(), "{asked:?}");
        serde_json::from_slice(&asked.stdout).unwrap()
    }

    /// Has the login file renewed, and returns what went wrong, with the folder of the project as `HERE`.
    fn fault(&self) -> String {
        let answer = self.renew();
        let fault = STANDARD.decode(answer["fault"].as_str().expect("something went wrong"));
        let here = self.project.folder.to_str().unwrap();
        String::from_utf8(fault.unwrap())
            .unwrap()
            .replace(here, "HERE")
    }
}

/// Returns the login of a tent as a file writes it, when `renewer` gets the argument.
fn written(argument: &str) -> Value {
    json!({"file": raw("policy.yaml"), "address": raw("api.example.com:443"),
        "rules": [raw(format!("renew: renewer {argument}"))], "environment": []})
}

/// Returns the record of a tent that was asked for at the time given.
fn record(process: u32, started: u32) -> String {
    let mut record: Value = serde_json::from_str(TENT_RECORD).unwrap();
    record["process_id"] = json!(process);
    record["started"] = json!(started);
    record.to_string()
}

#[test]
fn renews_by_the_newest_tent_with_the_settled_login() {
    let mut machine = Machine::new("renewal");
    machine.write_program("agent/helper", "echo by-agent > \"$HERE/helped\"");
    machine.write_program("tools/helper", "echo by-user > \"$HERE/helped\"");
    // The variable _ is set by the shell itself, as are PWD, SHLVL and OLDPWD.
    let script = format!(
        "helper\nenv | grep -av '^_=\\|^PWD=\\|^SHLVL=\\|^OLDPWD=' | sort > \"$HERE/environment\"\n\
         ls /proc/$$/fd > \"$HERE/open\"\n\
         streams=$(readlink /proc/$$/fd/0 /proc/$$/fd/1 /proc/$$/fd/2)\necho \"$streams\" > \"$HERE/streams\"\n\
         ls -A > \"$HERE/around\"\necho \"$1\" >> \"$HERE/runs\"\n\
         flock -n \"$HERE\"/run/tenter/login-* true || echo locked >> \"$HERE/runs\"\n\
         echo '{RENEWED}' > \"$HERE/login.json\""
    );
    machine.write_program("tools/renewer", &script);
    let old = machine.list("old").to_string();
    let mut settled = machine.list("right");
    settled["entries"][0]["login"]["renew"][1] = raw("less new");
    machine.add_tent(&record(1, 30), &old);
    machine.add_tent(&record(2, 10), &settled.to_string());
    machine.add_tent(&record(3, 20), &machine.list("right").to_string());
    // The tent in this folder has ended, and what is left of it can no longer be read.
    let ended = machine.add_tent("", "");
    machine.locks.pop();
    assert!(ended.join("tent.json").exists());

    let renewed = json!({"fault": null});
    assert_eq!(machine.renew(), renewed);
    let read = |name: &str| fs::read(machine.at(name)).unwrap();
    assert_eq!(read("runs"), b"right\nlocked\n");
    assert_eq!(read("helped"), b"by-user\n");
    assert_eq!(read("around"), b"");
    let tools = machine.at("tools");
    let environment = [
        b"HOME=/home/me\nMODE=\xff\nPATH=".as_slice(),
        tools.as_os_str().as_bytes(),
        b":/usr/bin\n",
    ];
    assert_eq!(read("environment"), environment.concat());
    // The shell itself has its script open under the number 10 or higher.
    let open = String::from_utf8(read("open")).unwrap();
    let handed: Vec<u32> = open
        .lines()
        .filter_map(|line| line.parse().ok())
        .filter(|&number| number < 10)
        .collect();
    assert_eq!(handed, [0, 1, 2]);
    assert_eq!(read("streams"), b"/dev/null\n".repeat(3));

    // The key is good now, so nothing is left to do.
    assert_eq!(machine.renew(), renewed);
    assert_eq!(read("runs"), b"right\nlocked\n");

    // A key is due only three minutes before its end.
    let end_in = |seconds: u64| {
        let now = SystemTime::now().duration_since(UNIX_EPOCH).unwrap();
        let key = json!({"key": {"end": now.as_secs() + seconds}});
        fs::write(machine.at("login.json"), key.to_string()).unwrap();
    };
    end_in(240);
    assert_eq!(machine.renew(), renewed);
    assert_eq!(read("runs"), b"right\nlocked\n");
    end_in(120);
    assert_eq!(machine.renew(), renewed);
    assert_eq!(read("runs"), b"right\nlocked\nright\nlocked\n");
    // The command can put right what an earlier run of it broke.
    fs::write(machine.at("login.json"), "nonsense").unwrap();
    assert_eq!(machine.renew(), renewed);
    assert_eq!(read("runs"), b"right\nlocked\n".repeat(3));
    // A command that breaks the file is run again on what it left.
    let breaks = "echo nonsense > \"$HERE/login.json\"\necho broke >> \"$HERE/runs\"";
    machine.write_program("tools/renewer", breaks);
    machine.end_key();
    for _ in 0..2 {
        let fault = machine.fault();
        assert!(
            fault.contains("did not get a later end from its renew command"),
            "{fault}"
        );
    }
    assert!(read("runs").ends_with(b"broke\nbroke\n"));
    let left: Vec<_> = fs::read_dir(machine.at("run/tenter"))
        .unwrap()
        .map(|entry| entry.unwrap().file_name().into_string().unwrap())
        .filter(|name| name.starts_with("renew-"))
        .collect();
    assert!(left.is_empty(), "{left:?}");

    fs::remove_file(machine.at("login.json")).unwrap();
    let missing = "the login file HERE/login.json is not renewed: the login file is missing";
    assert_eq!(machine.fault(), missing);
}

/// A login file whose times are played, and what came of the tries to renew it.
struct Played {
    timing: Timing<Duration>,
    begun: Instant,
    /// The time since `begun` by the clock that stands still while the machine sleeps.
    now: Duration,
    /// How long the machine has slept.
    slept: Duration,
    /// When the key ends, by the clock on the wall, which showed zero at `begun`.
    key_end: Duration,
    /// How long a try takes, and whether the key is good for hours after it.
    try_takes: Duration,
    helps: bool,
    /// Whether a try leaves a file that cannot be read, and whether the file is one now.
    breaks: bool,
    is_broken: bool,
    try_ends: Option<Duration>,
    tries: usize,
    /// How many faults were news.
    reports: usize,
}

const HOUR: Duration = Duration::from_hours(1);

impl Played {
    /// Returns a file whose key ends at the time given, and whose tries take no time and help.
    fn new(key_end: Duration) -> Self {
        Self {
            timing: Timing::new(),
            begun: Instant::now(),
            now: Duration::ZERO,
            slept: Duration::ZERO,
            key_end,
            try_takes: Duration::ZERO,
            helps: true,
            breaks: false,
            is_broken: false,
            try_ends: None,
            tries: 0,
            reports: 0,
        }
    }

    /// Lets a request wait for the login.
    fn ask(&mut self) {
        self.timing.ask(self.begun + self.now, self.now);
    }

    /// Lets the seconds pass, and returns for each request that got an answer how many it had waited.
    fn pass(&mut self, seconds: u64) -> Vec<(u64, Outcome)> {
        let until = self.now + Duration::from_secs(seconds);
        let mut answers = Vec::new();
        loop {
            let wall = self.now + self.slept;
            if self.try_ends.is_some_and(|end| end <= self.now) {
                self.try_ends = None;
                let fault: &[u8] = if self.helps { b"" } else { b"it did not help" };
                if self.helps {
                    self.key_end = wall + 10 * HOUR;
                }
                self.is_broken = self.breaks;
                self.reports += usize::from(self.timing.end_try(fault.to_vec()));
            }
            let [wall, end] = [wall, self.key_end].map(|time| time.as_nanos() as i128);
            let key = if self.is_broken {
                Key::Unreadable
            } else {
                Key::at(wall, Some(end))
            };
            let step = self.timing.look(self.begun + self.now, key);
            let waited = |(asked, outcome)| ((self.now - asked).as_secs(), outcome);
            answers.extend(step.answers.into_iter().map(waited));
            if step.begins_try {
                self.tries += 1;
                self.try_ends = Some(self.now + self.try_takes);
            }
            let look = step.next_look - self.begun;
            let next = self.try_ends.map_or(look, |end| end.min(look));
            self.now = next.min(until);
            if next >= until {
                return answers;
            }
        }
    }
}

#[test]
fn renews_a_key_in_time_and_holds_no_request_up_for_long() {
    const SECOND: Duration = Duration::from_secs(1);
    let ended = Duration::ZERO;

    let mut early = Played::new(600 * SECOND);
    early.pass(420);
    assert_eq!(early.tries, 0, "three minutes before the end");
    early.pass(1);
    assert_eq!(early.tries, 1, "less than three minutes before the end");
    early.pass(3000);
    assert_eq!(early.tries, 1, "after it was renewed");

    let mut quick = Played::new(ended);
    quick.ask();
    assert_eq!(quick.pass(1), [(0, Outcome::Renewed)]);

    let mut slow = Played::new(ended);
    slow.try_takes = 20 * SECOND;
    slow.ask();
    assert_eq!(slow.pass(60), [(20, Outcome::Renewed)]);
    assert_eq!(slow.tries, 1);

    // The tries are 30 seconds apart for five minutes, and five minutes apart after that.
    let mut helpless = Played::new(ended);
    helpless.helps = false;
    helpless.ask();
    assert_eq!(helpless.pass(331), [(30, Outcome::StillRenewing)]);
    assert_eq!(helpless.tries, 10);
    helpless.ask();
    assert_eq!(helpless.pass(1200), [(0, Outcome::NotRenewed)]);
    assert_eq!((helpless.tries, helpless.reports), (14, 1));
    // Its tries left the file readable, so they cannot be what breaks it later.
    assert!(!helpless.timing.can_be_broken_by_a_try());
    helpless.key_end = 10 * HOUR;
    helpless.ask();
    assert_eq!(helpless.pass(1), [(0, Outcome::Renewed)]);

    // A command that breaks the file is run again as often as one that does nothing.
    let mut breaking = Played::new(ended);
    (breaking.helps, breaking.breaks) = (false, true);
    breaking.ask();
    assert_eq!(breaking.pass(331), [(30, Outcome::StillRenewing)]);
    assert_eq!(breaking.tries, 10);
    breaking.ask();
    assert_eq!(breaking.pass(1), [(0, Outcome::NotRenewed)]);
    assert!(breaking.timing.can_be_broken_by_a_try());
    (breaking.helps, breaking.breaks) = (true, false);
    breaking.pass(300);
    assert_eq!(breaking.tries, 11);
    breaking.ask();
    assert_eq!(breaking.pass(1), [(0, Outcome::Renewed)]);

    let mut broken_by_another = Played::new(ended);
    broken_by_another.is_broken = true;
    broken_by_another.ask();
    assert_eq!(broken_by_another.pass(60), [(0, Outcome::StillRenewing)]);
    assert_eq!(broken_by_another.tries, 0);

    // Unless an earlier try may have broken it.
    let mut broken_before = Played::new(ended);
    broken_before.timing = Timing::after_tries();
    (broken_before.helps, broken_before.breaks) = (false, true);
    broken_before.is_broken = true;
    broken_before.ask();
    assert_eq!(broken_before.pass(31), [(30, Outcome::StillRenewing)]);
    assert_eq!(broken_before.tries, 2);

    let mut by_another = Played::new(ended);
    by_another.try_takes = 60 * SECOND;
    by_another.ask();
    assert_eq!(by_another.pass(5), []);
    by_another.key_end = 10 * HOUR;
    assert_eq!(by_another.pass(2), [(5, Outcome::Renewed)]);

    let mut asleep = Played::new(HOUR);
    asleep.pass(60);
    assert_eq!(asleep.tries, 0);
    asleep.slept = 8 * HOUR;
    asleep.ask();
    assert_eq!(asleep.pass(1), [(0, Outcome::Renewed)]);
    assert_eq!(asleep.tries, 1);

    // The time asleep is no time in which tries did not help.
    let mut woken = Played::new(ended);
    woken.helps = false;
    woken.pass(120);
    woken.slept = 8 * HOUR;
    woken.ask();
    assert_eq!(woken.pass(31), [(30, Outcome::StillRenewing)]);
}

#[test]
fn says_why_a_login_is_not_renewed() {
    const UNKNOWN: &str = "does not say where its agent can write";
    const HELPLESS: &str = "command that does not help";
    let mut machine = Machine::new("not-renewed");
    // It has a name of its own, since its folder comes first in PATH.
    machine.write_program("agent/planted", "echo ran > \"$HERE/ran\"");
    machine.write_program("tools/renewer", "echo ran > \"$HERE/ran\"");
    let right = machine.list("right").to_string();
    let mut nowhere = machine.list("right");
    nowhere["widest"] = json!([]);
    let mut by_agent = machine.list("right");
    by_agent["entries"][0]["login"]["renew"][0] =
        raw(machine.at("agent/planted").as_os_str().as_bytes());
    // Each comes with the record, the list and parts of what is said.
    let cases = [
        (
            "old form",
            OLD_RECORD.to_owned(),
            right.clone(),
            vec![
                "the tent of claude\u{fffd} in /home/me/webshop, which process 4711 runs, \
                 in the camp of /home/me/Code/webshop/_tenter",
                UNKNOWN,
            ],
        ),
        (
            "no record",
            "{".to_owned(),
            right.clone(),
            vec![
                "a tent, whose record in HERE/run/tenter/shop/tents/0 cannot be read",
                UNKNOWN,
            ],
        ),
        (
            "no list",
            record(7, 1),
            "{".to_owned(),
            vec!["which process 7 runs", UNKNOWN],
        ),
        (
            "nothing in the list",
            record(7, 1),
            nowhere.to_string(),
            vec![UNKNOWN],
        ),
        (
            "old login",
            record(7, 1),
            machine.list("old").to_string(),
            vec![
                "is not renewed: no live tent has the settled login; these tents have an old login for it, \
                 which is not renewed: the tent of claude in /home/me/Code/webshop, which process 7 runs, \
                 in the camp of /home/me/Code/webshop/_tenter",
            ],
        ),
        (
            "program of an agent",
            record(7, 1),
            by_agent.to_string(),
            vec![
                "is not renewed: tenter starts HERE/agent/planted outside the tents",
                "it lies in HERE/agent, which the tent of claude in /home/me/Code/webshop, which process 7 runs, \
                 in the camp of /home/me/Code/webshop/_tenter, opens for writing (policy.yaml:3)",
            ],
        ),
        (
            HELPLESS,
            record(7, 1),
            right,
            vec![
                "the login file HERE/login.json did not get a later end from its renew command; \
                 these folders were taken out of its PATH: \"HERE/agent\", since it leads to or through HERE/agent",
            ],
        ),
    ];
    for (name, record, list, parts) in cases {
        let tent = machine.add_tent(&record, &list);
        // The tent of this case has the file about its first process too.
        if name == "no list" {
            let record: Value = serde_json::from_str(TENT_RECORD).unwrap();
            let first = json!({"first_process": record["first_process"],
                "first_process_start": record["first_process_start"]});
            fs::write(tent.join("first-process"), first.to_string()).unwrap();
        }
        let answer = machine.renew();
        machine.locks.pop();
        fs::remove_dir_all(tent).unwrap();
        let fault = STANDARD
            .decode(answer["fault"].as_str().expect(name))
            .unwrap();
        let here = machine.project.folder.to_str().unwrap();
        let fault = String::from_utf8_lossy(&fault).replace(here, "HERE");
        for part in parts {
            assert!(fault.contains(part), "{name}: {fault}");
        }
        let has_run = machine.at("ran").exists();
        assert_eq!(has_run, name == HELPLESS, "{name}");
    }
}

#[test]
fn starts_no_program_that_an_agent_could_replace() {
    const BY_AGENT: &str = "which the tent of shop, opens for writing (policy.yaml:3)";
    let machine = Machine::new("replaceable");
    let here = machine.project.folder.to_str().unwrap();
    for folder in ["agent/deep", "safe"] {
        fs::create_dir_all(machine.at(folder)).unwrap();
    }
    for (path, content) in [
        ("safe/plain", "#! /bin/sh -e\n"),
        ("safe/by-agent", "#!HERE/agent/run -x\n"),
        ("agent/run", ""),
        ("safe/by-script", "#!HERE/safe/by-agent"),
        ("safe/run", ""),
        ("safe/relative", "#!sh\n"),
        ("safe/by-none", "#!HERE/none\n"),
    ] {
        fs::write(machine.at(path), content.replace("HERE", here)).unwrap();
        fs::set_permissions(machine.at(path), Permissions::from_mode(0o755)).unwrap();
    }
    // An agent can replace `agent/deep` by a link, and then decides where the way goes on.
    let through = machine.at("agent/deep").join("../../safe/run");
    symlink(through, machine.at("safe/through")).unwrap();
    symlink("../safe/run", machine.at("agent/to-safe")).unwrap();

    let search_path = format!("relative:{here}/safe");
    // The reason is empty for a program that can be started.
    for (program, reason) in [
        ("plain", ""),
        ("HERE/safe/run", ""),
        ("by-agent", BY_AGENT),
        ("by-script", BY_AGENT),
        ("through", BY_AGENT),
        ("HERE/agent/to-safe", BY_AGENT),
        ("relative", "names no program by its full path"),
        ("by-none", "which is not on this machine"),
        ("gone", "gone is not a program on this machine"),
    ] {
        let mut list = machine.list("right");
        list["entries"][0]["login"]["renew"][0] = raw(program.replace("HERE", here));
        let list: List = serde_json::from_value(list).unwrap();
        let login = list.entries[0].login.as_ref().unwrap();
        let writer = Writer {
            list: &list,
            tent: Some(b"the tent of shop"),
        };
        let renew = login.renew.as_ref().unwrap();
        let checked = check_program(
            &renew[0],
            search_path.as_bytes(),
            &[writer],
            "renew a login",
        );
        let (is_replaceable, said) = match checked {
            Ok(_) => (false, Vec::new()),
            Err(Unfit::Replaceable { reason, .. }) => (true, reason),
            Err(Unfit::Unstartable(reason)) => (false, reason),
        };
        let said = String::from_utf8(said).unwrap();
        assert_eq!(said.is_empty(), reason.is_empty(), "{program}: {said}");
        assert!(said.contains(reason), "{program}: {said}");
        assert_eq!(is_replaceable, reason == BY_AGENT, "{program}: {said}");
    }
}

#[test]
fn takes_folders_that_lead_to_an_agent_out_of_the_search_path() {
    let mut machine = Machine::new("search-path");
    machine.write_program("agent/helper", "true");
    machine.write_program("tools/renewer", "echo \"$PATH\" > \"$HERE/path\"");
    fs::create_dir_all(machine.at("agent/shared")).unwrap();
    // The kernel takes no name of more than 255 bytes.
    let too_long = "a".repeat(256);
    for (folder, link, target) in [
        ("links", "helper", "../agent/helper"),
        ("dead", "helper", "nowhere/../helper"),
        ("ring", "helper", "helper"),
        ("inside", "helper", "../tools/renewer/helper"),
        ("long", "helper", too_long.as_str()),
        ("through", "sh", "../agent/../tools/renewer"),
        ("fine", "renewer", "../tools/renewer"),
        // No agent can make what is missing here.
        ("fine", "helper", "nowhere"),
    ] {
        fs::create_dir_all(machine.at(folder)).unwrap();
        symlink(target, machine.at(folder).join(link)).unwrap();
    }
    symlink("agent", machine.at("alias")).unwrap();
    machine.write_program("holder/helper", "true");
    fs::create_dir(machine.at("fine/inner")).unwrap();
    let mut list = machine.list("right");
    // A folder that is open for writing in one of `PATH` gives an agent no program there, and a file does.
    let opened = ["fine/inner", "holder/helper"];
    let opened = opened.map(|path| lists::place(machine.at(path).as_os_str().as_bytes(), "write"));
    list["widest"].as_array_mut().unwrap().extend(opened);
    let here = machine.project.folder.to_str().unwrap().to_owned();
    let folders = [
        "agent/shared",
        "alias",
        "links",
        "dead",
        "ring",
        "inside",
        "long",
        "holder",
        "through",
        "fine",
        "gone",
        "tools",
    ];
    let folders = folders.map(|folder| format!("{here}/{folder}"));
    list["outside_path"] = raw(format!("relative::{}", folders.join(":")));
    machine.add_tent(&record(7, 1), &list.to_string());
    let fault = machine.fault();
    let kept = fs::read_to_string(machine.at("path")).unwrap();
    assert_eq!(kept, format!("{here}/fine:{here}/gone:{here}/tools\n"));
    for part in [
        "\"relative\", since it is no full path; \"\", since it is no full path",
        "\"HERE/agent/shared\", since it leads to or through HERE/agent",
        "\"HERE/alias\", since it leads to or through HERE/agent",
        "\"HERE/links\", since the link HERE/links/helper in it leads to or through HERE/agent",
        "\"HERE/dead\", since the link HERE/dead/helper in it leads to nothing that can be looked up",
        "\"HERE/ring\", since the link HERE/ring/helper in it leads to nothing that can be looked up",
        "\"HERE/inside\", since the link HERE/inside/helper in it leads to nothing that can be looked up",
        "\"HERE/long\", since the link HERE/long/helper in it leads to nothing that can be looked up",
        "\"HERE/holder\", since it holds HERE/holder/helper, which the tent of claude",
        "\"HERE/through\", since the link HERE/through/sh in it leads to or through HERE/agent",
    ] {
        assert!(fault.contains(part), "{fault}: {part}");
    }
}

/// Makes the file at the path as the state in the example says.
fn put(state: &Value, path: &Path) {
    let mut content = state["content"].as_str().unwrap().as_bytes().to_vec();
    let size = state["size"].as_u64().unwrap() as usize;
    content.resize(size.max(content.len()), b' ');
    match state["kind"].as_str().unwrap() {
        "file" => fs::write(path, content).unwrap(),
        "link" => {
            let real = path.with_extension("real");
            fs::write(&real, content).unwrap();
            symlink(real, path).unwrap();
        }
        "pipe" => assert!(Command::new("mkfifo").arg(path).status().unwrap().success()),
        "gone" if path.exists() => fs::remove_file(path).unwrap(),
        "gone" => {}
        kind => panic!("there is no kind {kind}"),
    }
}

#[test]
fn reads_only_whole_ordinary_login_files() {
    const CHANGE: Duration = Duration::from_millis(100);
    let project = Project::new("login-files");
    let example: Value = serde_json::from_str(LOGIN_FILES).unwrap();
    let cases = example["cases"].as_array().unwrap();
    assert!(!cases.is_empty());
    for (number, case) in cases.iter().enumerate() {
        let name = &case["name"];
        let path = project.folder.join(format!("{number}.json"));
        put(&case["first"], &path);
        let begun = Instant::now();
        let read = thread::scope(|scope| {
            if !case["later"].is_null() {
                scope.spawn(|| {
                    thread::sleep(CHANGE);
                    let changed = path.with_extension("new");
                    put(&case["later"], &changed);
                    // The file must not be seen empty on its way to its new content.
                    if changed.exists() {
                        fs::rename(changed, &path).unwrap();
                    } else {
                        fs::remove_file(&path).unwrap();
                    }
                });
            }
            LoginFile::read(&path)
        });
        let took = begun.elapsed();
        let found = match read {
            Ok(_) => "whole",
            Err(Unusable::Missing) => "missing",
            Err(Unusable::NotWhole) => "not whole",
            Err(Unusable::TooLarge) => "too large",
            Err(Unusable::NotOrdinary) => "not ordinary",
            Err(Unusable::Refused(rustix::io::Errno::LOOP)) => "link",
            Err(Unusable::Refused(error)) => panic!("{name}: {error}"),
        };
        assert_eq!(case["found"], found, "{name}");
        let least = match found {
            _ if !case["later"].is_null() => CHANGE,
            "not whole" => Duration::from_secs(1),
            _ => Duration::ZERO,
        };
        assert!(took >= least, "{name} took {took:?}");
    }
}

#[test]
fn tells_when_a_key_ends() {
    let project = Project::new("ends-of-keys");
    let example: Value = serde_json::from_str(ENDS).unwrap();
    let path = project.folder.join("login.json");
    fs::write(&path, example["file"].to_string()).unwrap();
    let file = LoginFile::read(&path).unwrap();
    let end = |field: &str| {
        let field: Vec<_> = field.split('.').map(Into::into).collect();
        file.end(&field)
    };
    let ends = example["ends"].as_object().unwrap();
    let without = example["without_end"].as_array().unwrap();
    assert!(!ends.is_empty() && !without.is_empty());
    for (field, want) in ends {
        let got = end(field).unwrap_or_else(|| panic!("{field} has no end"));
        let got = format!("{}.{:09}", got / 1_000_000_000, got % 1_000_000_000);
        assert_eq!(want, &got, "{field}");
    }
    for field in without {
        assert_eq!(end(field.as_str().unwrap()), None, "{field}");
    }
}

#[test]
fn takes_what_is_settled_in_its_one_form() {
    let right: Value = serde_json::from_str(SETTLED).unwrap();
    let settled = read_settled(SETTLED.as_bytes()).unwrap();
    assert_eq!(
        serde_json::to_value(&settled.logins).unwrap(),
        right["logins"]
    );
    assert!(settled.outside.is_empty());
    // Nothing is settled in a new camp.
    assert!(read_settled(b"").unwrap().is_empty());
    let with = |field: &str, value: Value| {
        let mut changed = right.clone();
        changed[field] = value;
        changed.to_string()
    };
    let commands = json!([{
        "file": raw("/p/policy.yaml"), "name": raw("start-db"), "words": [raw("docker"), raw("start")],
        "takes_arguments": false, "program": raw("/usr/bin/docker"),
    }]);
    let settled = read_settled(with("outside", commands.clone()).as_bytes()).unwrap();
    assert_eq!(serde_json::to_value(&settled.outside).unwrap(), commands);
    let why_not = |content: &[u8]| read_settled(content).err();
    let mut newer = with("new", json!(1));
    newer = newer.replace("\"version\":2", "\"version\":3");
    for other in [with("version", json!(1)), newer] {
        let reason = why_not(other.as_bytes());
        assert_eq!(reason, Some(UnreadForm::OtherVersion), "{other}");
    }
    for wrong in [
        with("new", json!(1)),
        with("logins", Value::Null),
        with("outside", Value::Null),
        with("own_git_doorman", Value::Null),
        "{\"version\": 2}".to_owned(),
        SETTLED.replacen('{', "{\"version\": 2,", 1),
        SETTLED.replace("YXBpLmV4YW1wbGUuY29tOjQ0Mw==", "api.example.com"),
        SETTLED.replace("[\"a2V5OiBhLmI=\"]", "null"),
    ] {
        let reason = why_not(wrong.as_bytes());
        assert_eq!(reason, Some(UnreadForm::Damaged), "{wrong}");
    }
    let old = include_str!("../../examples/v1.1.0/settled-logins.base64");
    let old = STANDARD.decode(old.trim()).unwrap();
    assert_eq!(why_not(&old), Some(UnreadForm::OtherVersion), "v1.1.0");
    let cut_off = &old[..old.len() - 1];
    assert_eq!(why_not(cut_off), Some(UnreadForm::Damaged), "cut off");
}

#[test]
fn signals_no_process_that_got_the_number_of_another() {
    let mut child = Command::new("sleep").arg("60").spawn().unwrap();
    let process = Pid::from_child(&child);
    let started = start_time(process).unwrap();
    // The number is right each time, and only the last start time is that of the child.
    for another in [0, started - 1, started + 1] {
        signal_started(process, another, &[Signal::KILL]).unwrap();
    }
    signal_started(process, started, &[Signal::TERM]).unwrap();
    let ended = child.wait().unwrap();
    assert_eq!(ended.signal(), Some(Signal::TERM.as_raw()));
    // A process that is gone is no fault.
    signal_started(process, started, &[Signal::KILL]).unwrap();
}
