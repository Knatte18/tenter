//! Tests the camp daemon from outside: how it is started and asked, what passes between it and its proxy,
//! when it ends, and which files it opens in `.tenter`.

mod daemons;
mod lists;
mod tents;

use std::fs::{self, File};
use std::io::Write;
use std::net::Shutdown;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{PermissionsExt, symlink};
use std::os::unix::process::ExitStatusExt;
use std::path::Path;
use std::process::Command;
use std::thread;
use std::time::{Duration, Instant};

use rustix::process::{Resource, Rlimit, Signal, prlimit};
use serde_json::{Value, json};
use tenter::camp::process::start_time;

use daemons::{
    Daemon, LiveTent, RELAY, answer_on, ask_to_serve, connect, install_script, messages,
    request_example, some_variables, start_program,
};
use lists::{place, raw, right_list};
use tents::{Project, TENTER};

const CAMP_RECORD: &str = include_str!("kept/record-of-a-camp.json");
const DAEMON_RECORD: &str = include_str!("kept/record-of-a-daemon.json");
const FILES: &str = include_str!("../../examples/files-in-the-records.json");

const GIT: &str = "/usr/bin/git";

/// Returns the finished list of a tent with the network of the example, and beside that a secret for `renew`.
fn example_list() -> Value {
    let mut list = right_list()["finished"].take();
    let example = messages();
    let network = example["proxy"]["serve"]["network"].as_object().unwrap();
    for (name, value) in network {
        list[name] = value.clone();
    }
    let secret = json!([{"name": raw("SHOP_SECRET"), "value": raw("secret")}]);
    list["entries"][0]["login"]["renew_environment"] = secret;
    list
}

/// Returns what the file of faults of the project holds, which is empty when it is missing.
fn faults(project: &Project) -> String {
    fs::read_to_string(project.around.join(".tenter/faults")).unwrap_or_default()
}

#[test]
fn serves_a_live_tent_in_the_agreed_forms_until_it_ends() {
    let project = Project::new("daemon-forms");
    let camp = project.around.join("camp");
    let (example, request) = (messages(), request_example());
    let tent = LiveTent::new(&project, "shop", &example_list(), Path::new(GIT));

    let mut daemon = Daemon::begin(&project, &some_variables(), RELAY);
    assert_eq!(
        daemon.proxy().hear(),
        Some(example["proxy"]["first"].clone())
    );
    daemon.proxy().say(&example["helper"]["ready"]);
    let mut serve = example["proxy"]["serve"].clone();
    serve["socket_folder"] = raw(tent.folder.join("sockets").as_os_str().as_bytes());
    assert_eq!(daemon.proxy().hear(), Some(serve));
    daemon.proxy().say(&example["helper"]["report"]);
    daemon.proxy().say(&example["helper"]["serves"]);
    assert_eq!(daemon.answer(), json!({"serves": true, "reason": ""}));
    let told = faults(&project);
    assert!(
        told.ends_with(" a command of git was not cleared up after\n"),
        "{told}"
    );
    let started = fs::read_to_string(camp.join("proxy-process")).unwrap();
    let records = project.around.join(".tenter");
    let paths = [&camp, &records].map(|path| path.to_str().unwrap());
    assert_eq!(started.lines().skip(1).collect::<Vec<_>>(), paths);

    let mut record: Value = serde_json::from_str(DAEMON_RECORD).unwrap();
    record["process_id"] = json!(daemon.number().as_raw_nonzero().get());
    record["process_start"] = json!(start_time(daemon.number()).unwrap());
    let written = fs::read_to_string(camp.join("program.json")).unwrap();
    assert_eq!(serde_json::from_str::<Value>(&written).unwrap(), record);
    let second = start_program(Path::new(TENTER), &project, &some_variables());
    let second = second.wait_with_output().unwrap();
    assert_eq!(second.status.code(), Some(1));
    let refused: Value = serde_json::from_slice(&second.stdout).unwrap();
    assert_eq!(refused["serves"], false);
    let reason = refused["reason"].as_str().unwrap();
    assert!(
        reason.ends_with("the camp daemon runs already"),
        "{refused}"
    );

    // The tent is served already, so the proxy hears nothing of the request.
    assert_eq!(request["request"], json!({"version": 6, "tent": "shop"}));
    let served = answer_on(ask_to_serve(&project, 6, "shop"));
    assert_eq!(served.as_ref(), Some(&request["answers"]["serves"]));
    let older = answer_on(ask_to_serve(&project, 5, "shop"));
    assert_eq!(older.as_ref(), Some(&request["answers"]["refused"]));

    // The tent's own socket takes a proposal, and nothing that the socket of the camp takes.
    let ask_camp = |sent: &Value| {
        let mut connection = connect(&tent.folder.join("sockets"), "ask").unwrap();
        write!(connection, "{sent}").unwrap();
        connection.shutdown(Shutdown::Write).unwrap();
        answer_on(connection).unwrap()
    };
    let mut asked =
        json!({"version": 1, "key": "commands", "value": "jq", "reason": "it reads the answers"});
    let kept = json!({"version": 1, "number": 1, "refusal": ""});
    assert_eq!(ask_camp(&asked), kept);
    let refused = ask_camp(&request["request"]);
    assert_eq!(refused["number"], Value::Null, "{refused}");
    let proposal = fs::read(records.join("proposals/1.json")).unwrap();
    asked["tent"] = raw("shop");
    asked["folder"] = example["proxy"]["serve"]["network"]["start_folder"].clone();
    assert_eq!(serde_json::from_slice::<Value>(&proposal).unwrap(), asked);
    assert!(!records.join("proposals/2.json").exists());

    // The login file of the example is missing, and a request then finds that out by itself.
    daemon.proxy().say(&example["helper"]["wait"]);
    assert_eq!(
        daemon.proxy().hear(),
        Some(example["daemon"]["waited"].clone())
    );
    let gone = json!({"message": "wait", "number": 8, "tent": raw("gone"), "entry": 0});
    daemon.proxy().say(gone);
    let want = json!({"message": "waited", "number": 8, "result": "still-renewing"});
    assert_eq!(daemon.proxy().hear(), Some(want));

    drop(tent);
    assert_eq!(
        daemon.proxy().hear(),
        Some(example["daemon"]["forget"].clone())
    );
    daemon.ask_to_end(Signal::INT);
    assert_eq!(daemon.proxy().hear(), None);
    let last = json!({"message": "report", "text": raw("ending")});
    daemon.proxy().say(last);
    daemon.close_proxy();
    assert!(daemon.wait().success());
    let told = faults(&project);
    assert!(told.ends_with(" ending\n"), "{told}");
    let lock = File::open(camp.join("program.lock")).unwrap();
    lock.try_lock().unwrap();
}

#[test]
fn renews_a_file_that_its_command_broke_also_for_a_later_tent() {
    let project = Project::new("daemon-broke");
    let camp = project.around.join("camp");
    let at = |name: &str| project.folder.join(name);
    let (login, runs) = (at("login.json"), at("runs"));
    fs::write(&login, r#"{"key":{"end":1}}"#).unwrap();
    fs::create_dir(at("tools")).unwrap();
    let script = format!(
        "#!/bin/sh\necho nonsense > '{}'\necho broke >> '{}'\n",
        login.display(),
        runs.display()
    );
    install_script(&at("tools/renewer"), &script);

    let mut list = example_list();
    let entry = &mut list["entries"][0];
    entry["host"] = raw("api.example.com");
    entry["login"]["file"] = raw(login.as_os_str().as_bytes());
    entry["login"]["expires"] = json!([raw("key"), raw("end")]);
    entry["login"]["renew"] = json!([raw("renewer")]);
    let settled = json!({"file": raw("policy.yaml"), "address": raw("api.example.com:443"),
        "rules": [raw("renew: renewer")], "environment": []});
    list["logins"] = json!([settled]);
    list["home"] = raw("/home/me");
    list["outside_path"] = raw(format!("{}:/usr/bin", at("tools").display()));
    let mut open = place(at("agent").as_os_str().as_bytes(), "write");
    open["decider"] = json!({"file": raw("policy.yaml"), "line": 3});
    list["widest"] = json!([open]);

    let mut daemon = Daemon::start(&project, &json!({"environment": []}));
    fs::write(camp.join("camp.json"), CAMP_RECORD).unwrap();
    let settled = json!({"version": 2, "logins": [settled]});
    fs::write(camp.join("logins"), settled.to_string()).unwrap();
    // The daemon gives no sign when a try begins or ends.
    let wait_until = |is_there: &dyn Fn() -> bool| {
        let deadline = Instant::now() + Duration::from_secs(30);
        while !is_there() {
            assert!(Instant::now() < deadline, "{}", faults(&project));
            thread::sleep(Duration::from_millis(20));
        }
    };
    let first = LiveTent::new(&project, "first", &list, Path::new(GIT));
    daemon.serve("first");
    // The fault is written when the try has ended, so no try is under way at the end of the tent.
    wait_until(&|| faults(&project).contains("did not get a later end"));
    drop(first);
    assert_eq!(daemon.proxy().hear_of("forget"), raw("first"));

    let _second = LiveTent::new(&project, "second", &list, Path::new(GIT));
    daemon.serve("second");
    wait_until(&|| fs::read_to_string(&runs).unwrap() == "broke\nbroke\n");
}

#[test]
fn serves_a_tent_only_while_it_lives_and_when_the_proxy_does() {
    let project = Project::new("daemon-refuses");
    let make = |name| LiveTent::new(&project, name, &example_list(), Path::new(GIT));
    let older = make("older");
    let file = older.folder.join("tent.json");
    let mut record: Value = serde_json::from_str(&fs::read_to_string(&file).unwrap()).unwrap();
    record["version"] = json!(3);
    fs::write(&file, record.to_string()).unwrap();
    // The proxy is not told of the tent of the older version, and that is no fault.
    let mut daemon = Daemon::start(&project, &json!({"environment": []}));
    assert_eq!(faults(&project), "");
    let reason = |answer: Option<Value>| answer.unwrap()["reason"].as_str().unwrap().to_owned();
    let answer = reason(answer_on(ask_to_serve(&project, 6, "older")));
    assert!(
        answer.ends_with("was made by another version of tenter"),
        "{answer}"
    );

    let _shut = make("shut");
    let asked = ask_to_serve(&project, 6, "shut");
    let mut refused = messages()["helper"]["refused"].take();
    refused["tent"] = daemon.proxy().hear_of("serve");
    daemon.proxy().say(refused);
    assert_eq!(reason(answer_on(asked)), "the socket folder is gone");
    assert_eq!(daemon.proxy().hear_of("forget"), raw("shut"));

    let ending = make("ending");
    let asked = ask_to_serve(&project, 6, "ending");
    let named = daemon.proxy().hear_of("serve");
    // The daemon must not hold up every other camp while it waits for its proxy.
    let lock = File::open(project.around.join("lock")).unwrap();
    lock.try_lock().unwrap();
    drop(lock);
    drop(ending);
    daemon.proxy().say_served(named);
    assert_eq!(reason(answer_on(asked)), "the tent has ended");
    assert_eq!(daemon.proxy().hear_of("forget"), raw("ending"));

    let _waiting = make("waiting");
    let asked = ask_to_serve(&project, 6, "waiting");
    daemon.proxy().hear_of("serve");
    daemon.ask_to_end(Signal::HUP);
    assert_eq!(answer_on(asked), None);
    assert_eq!(daemon.proxy().hear(), None);
    daemon.close_proxy();
    assert!(daemon.wait().success());
}

#[test]
fn ends_and_says_why_when_the_proxy_fails_or_memory_runs_out() {
    const READY: &str = r#"{"version":2,"commit":null,"refusal":null}"#;
    let unready = messages()["helper"]["not_ready"].to_string();
    // The proxy, its answer to the first message, what it says once a tent is served, and what is told of it.
    // A proxy that is never ready says nothing later. A line break at the end means that nothing more is told.
    let cases = [
        (
            "ends by itself",
            "#!/bin/sh\nprintf 'no such word\\nand more\\n' >&2\nexit 1\n",
            None,
            None,
            "it ended with exit status: 1: no such word\n",
        ),
        (
            "ends without a word",
            "#!/bin/sh\nkill -KILL $$\n",
            None,
            None,
            "it ended with signal: 9 (SIGKILL)\n",
        ),
        (
            "gets no memory",
            "#!/bin/sh\nprintf 'fatal error: failed to reserve page summary memory\\n\\ngoroutine 1\\n' >&2\nexit 2\n",
            None,
            None,
            "exit status: 2: fatal error: failed to reserve page summary memory: the likely cause is \
             the limits on memory of the shell that tenter up runs in, which ulimit -a shows\n",
        ),
        (
            "is not ready",
            RELAY,
            Some(unready.as_str()),
            None,
            "its helper tenter-proxy is not ready: the camp daemon is of another version of tenter",
        ),
        (
            "has another version",
            RELAY,
            Some(r#"{"version":3,"refusal":null,"new":1}"#),
            None,
            "it is of another version of tenter: install all of tenter's files from the same version",
        ),
        (
            "says a field twice",
            RELAY,
            Some(r#"{"version":2,"commit":null,"refusal":null,"refusal":null}"#),
            None,
            "it said what cannot be read",
        ),
        (
            "answers about a tent that nobody named",
            RELAY,
            Some(READY),
            Some(r#"{"message":"serves","tent":"bm9ib2R5","refusal":null}"#),
            "failed: it answered about a tent that it was not asked about",
        ),
        (
            "waits for an entry without a login",
            RELAY,
            Some(READY),
            Some(r#"{"message":"wait","number":1,"tent":"c2hvcA==","entry":1}"#),
            "failed: it asked about an entry without a login that is renewed",
        ),
    ];
    let mut list = example_list();
    let mut open = list["entries"][0].clone();
    open["login"] = Value::Null;
    list["entries"].as_array_mut().unwrap().push(open);
    for (number, (name, proxy, first, later, want)) in cases.into_iter().enumerate() {
        let project = Project::new(&format!("daemon-fails-{number}"));
        let mut daemon = Daemon::begin(&project, &json!({"environment": []}), proxy);
        if let Some(first) = first {
            daemon.proxy().say(first);
            // An answer is lost when the test closes its end before the proxy holds the pipe.
            daemon.proxy().hear();
        }
        let mut tent = None;
        if let Some(later) = later {
            assert_eq!(daemon.answer()["serves"], true, "{name}");
            tent = Some(LiveTent::new(&project, "shop", &list, Path::new(GIT)));
            daemon.serve("shop");
            daemon.proxy().say(later);
        }
        daemon.close_proxy();
        if later.is_none() {
            let answer = daemon.answer();
            assert_eq!(answer["serves"], false, "{name}");
            let reason = format!("{}\n", answer["reason"].as_str().unwrap());
            assert!(reason.contains(want), "{name}: {reason}");
        }
        assert_eq!(daemon.wait().code(), Some(1), "{name}");
        let told = faults(&project);
        assert!(told.contains(want), "{name}: {told}");
        drop(tent);
    }

    // This proxy is fine, and says more than the daemon then has memory for.
    let project = Project::new("daemon-lacks-memory");
    let says_much = format!(
        "#!/bin/sh\nread -r first <&3\necho '{READY}' >&3\nread -r go <\"$1/answers\"\n\
         /usr/bin/head -c 1000000 /dev/zero | /usr/bin/tr '\\0' a >&3\n"
    );
    let mut daemon = Daemon::begin(&project, &json!({"environment": []}), &says_much);
    assert_eq!(daemon.answer()["serves"], true);
    let little = Rlimit {
        current: Some(1 << 20),
        maximum: Some(1 << 20),
    };
    prlimit(Some(daemon.number()), Resource::As, little).unwrap();
    daemon.proxy().say("go");
    assert_eq!(daemon.wait().signal(), Some(Signal::ABORT.as_raw()));
    let told = faults(&project);
    let want = " the camp daemon ended, most likely for lack of memory: ";
    assert!(
        told.contains(want) && told.lines().count() == 1 && told.ends_with('\n'),
        "{told}"
    );

    // A signal from outside to abort ends the daemon too.
    let project = Project::new("daemon-aborted");
    let mut daemon = Daemon::begin(&project, &json!({"environment": []}), RELAY);
    daemon.proxy().say(READY);
    daemon.proxy().hear();
    assert_eq!(daemon.answer()["serves"], true);
    daemon.ask_to_end(Signal::ABORT);
    // A daemon that lives on ends for what it cannot read, so the wait below cannot hang.
    daemon.proxy().say("{}");
    assert_eq!(daemon.wait().signal(), Some(Signal::ABORT.as_raw()));
}

#[test]
fn writes_faults_only_in_an_ordinary_file_in_the_records() {
    const BEFORE: &str = "before\n";
    let example: Value = serde_json::from_str(FILES).unwrap();
    let cases = example["cases"].as_array().unwrap();
    assert!(!cases.is_empty());
    for (number, case) in cases.iter().enumerate() {
        let name = &case["name"];
        let project = Project::new(&format!("daemon-records-{number}"));
        let records = project.around.join(".tenter");
        let (file, target) = (records.join("faults"), project.around.join("target"));
        fs::write(&target, BEFORE).unwrap();
        match case["folder"].as_str().unwrap() {
            "missing" => {}
            "ordinary" => fs::create_dir(&records).unwrap(),
            "link" => symlink(&project.folder, &records).unwrap(),
            folder => panic!("there is no folder {folder}"),
        }
        match case["file"].as_str().unwrap() {
            "missing" => {}
            "ordinary" => fs::write(&file, BEFORE).unwrap(),
            "link" => symlink(&target, &file).unwrap(),
            "pipe" => assert!(
                Command::new("mkfifo")
                    .arg(&file)
                    .status()
                    .unwrap()
                    .success()
            ),
            "folder" => fs::create_dir(&file).unwrap(),
            file => panic!("there is no file {file}"),
        }

        // There is no camp, so the daemon has a fault to write.
        let variables = json!({"environment": []});
        let daemon = start_program(Path::new(TENTER), &project, &variables);
        let ended = daemon.wait_with_output().unwrap();
        assert_eq!(ended.status.code(), Some(1), "{name}: {ended:?}");

        if case["is_opened"].as_bool().unwrap() {
            let written = fs::read_to_string(&file).unwrap();
            let had = if case["file"] == "ordinary" {
                BEFORE
            } else {
                ""
            };
            let added = written.strip_prefix(had).unwrap();
            assert_eq!(added.lines().count(), 1, "{name}: {written}");
            assert!(added.contains("it could not start"), "{name}: {written}");
        }
        assert_eq!(fs::read_to_string(&target).unwrap(), BEFORE, "{name}");
        assert_eq!(fs::read_dir(&project.folder).unwrap().count(), 0, "{name}");
        let ignored = fs::read_to_string(records.join(".gitignore")).unwrap_or_default();
        if case["folder"] == "missing" {
            assert_eq!(example["ignored"], ignored, "{name}");
            let mode = fs::metadata(&records).unwrap().permissions().mode();
            assert_eq!(example["folder_rights"], format!("{:o}", mode & 0o777));
        } else {
            assert_eq!(ignored, "", "{name}");
        }
    }
}
