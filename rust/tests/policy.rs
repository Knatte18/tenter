//! Tests which policies and packs are refused and on which line, and what the others become.

use serde_json::Value;
use tenter::policy::{
    AddedHeader, Address, Entry, Environment, Key, LineError, Lines, Login, Memory, Name,
    OutsideLine, Path, PathForm, PathLine, Position, Request, Variable, add_packs, add_value,
    lines_with_packs, read_pack, read_policy,
};

/// The name of the file that is read, in every position.
const FILE: &[u8] = b"the-file";

/// The hosts, the default port and the paths that both sides judge alike.
const RULES: &str = include_str!("../../examples/rules-of-a-request.json");

/// Which of the two sorts of file a case is.
#[derive(Clone, Copy)]
enum Sort {
    Policy,
    Pack,
}

/// Returns the path that the line names with the home folder `/home/me`
/// and the variables `SHARED`, `EMPTY`, `WORD` and `STAR`.
fn resolve(line: &PathLine) -> Result<Path, LineError> {
    line.resolve(&Environment {
        home: b"/home/me",
        variable: &|name| match name {
            "SHARED" => Some(b"/data/".to_vec()),
            "EMPTY" => Some(Vec::new()),
            "WORD" => Some(b"docs".to_vec()),
            "STAR" => Some(b"/data/*".to_vec()),
            _ => None,
        },
    })
}

/// Returns every path line in the lines.
fn path_lines(lines: &Lines) -> Vec<&PathLine> {
    let listed = [
        &lines.write,
        &lines.cache,
        &lines.lock_files,
        &lines.read,
        &lines.exclude,
        &lines.scripts,
        &lines.sockets,
    ];
    let places = lines.files.iter().map(|file| &file.place);
    listed.into_iter().flatten().chain(places).collect()
}

/// Reads the content, and resolves each of its path lines.
fn read_and_resolve(sort: Sort, content: &[u8]) -> Result<(), LineError> {
    let lines = match sort {
        Sort::Pack => read_pack(FILE, content)?,
        Sort::Policy => {
            let policy = read_policy(FILE, content)?;
            resolve(&policy.path)?;
            policy.lines
        }
    };
    path_lines(&lines)
        .into_iter()
        .try_for_each(|line| resolve(line).map(drop))
}

/// Checks that the content is refused on the line, for a reason that holds the text.
fn check_refused(name: &str, sort: Sort, content: &[u8], line: usize, reason: &str) {
    let refusal = read_and_resolve(sort, content).expect_err(name);
    let said = String::from_utf8(refusal.reason).unwrap();
    assert_eq!(&*refusal.position.file, FILE, "{name}");
    assert_eq!(refusal.position.line, line, "{name}: {said}");
    assert!(said.contains(reason), "{name}: {said}");
}

/// Returns the position of a line in the file.
fn at(line: usize) -> Position {
    Position {
        file: FILE.into(),
        line,
    }
}

/// Returns the texts as a list of names holds them.
fn texts(all: &[&str]) -> Vec<String> {
    all.iter().map(|&text| text.to_owned()).collect()
}

#[test]
#[rustfmt::skip]
fn refuses_a_wrong_line_with_file_and_line() {
    use Sort::{Pack, Policy};
    let cases = [
        ("misspelt key", Policy, "path: ..\nexlude: [.env]", 2, "unknown key exlude: did you mean exclude?"),
        ("key with a capital letter", Policy, "path: ..\nRead: [.]", 2, "did you mean read?"),
        ("key like no other", Policy, "path: ..\ncolour: [.]", 2, "tenter knows path, packs, git, memory, write, read, exclude, sockets, outside, commands, scripts, network, env and files"),
        ("key like no other in a pack", Pack, "colour: [/a]", 1, "tenter knows write, read, exclude, cache, "),
        ("misspelt key in an address with rules", Pack, "network: [{adress: a.example.com}]", 1, "did you mean address?"),
        ("list as a key", Policy, "path: ..\n[a]: b", 2, "[a] is a list, which cannot be a key"),
        ("map as a key", Policy, "path: ..\n{a: b}: b", 2, "{a: b} is a map, which cannot be a key"),
        ("empty key", Policy, "path: ..\n'': b", 2, "the key is empty"),
        ("empty key with no ?", Policy, "path: .. # ?\n\n: b", 3, "the key is empty"),
        ("lone ?", Policy, "?", 1, "the key is empty"),
        ("lone ? before empty lines", Policy, "path: ..\n?\n\n\n", 2, "the key is empty"),
        ("lone ? before a value", Policy, "path: ..\n? # ?\n\n: b", 2, "the key is empty"),
        ("lone ? in braces", Policy, "path: ..\nfiles: {/a: b,\n?\n: c}", 3, "the key is empty"),
        ("key after a ? with no value", Policy, "path: ..\n? read\n\n", 2, "read has an empty value"),
        ("empty name of a variable", Policy, "path: ..\nenv: ['=x']", 2, "the name before the = is empty"),
        ("empty name of a variable in a path", Policy, "path: ..\nread: ['${env:}/a']", 2, "the name after ${env: is empty"),
        ("key given twice", Policy, "path: ..\nread: [.]\nread: [.]", 3, "twice, first on line 2"),
        ("file given twice", Policy, "path: ..\nfiles:\n  /a: a\n  /a: b", 4, "twice"),
        ("text for a list", Policy, "path: ..\nwrite: .", 2, "list"),
        ("list for a text", Policy, "path: [..]", 1, "path"),
        ("list in a list", Policy, "path: ..\nread:\n  - .\n  - [.]", 4, "read"),
        ("nothing for a list", Policy, "path: ..\nread:", 2, "read has an empty value"),
        ("nothing in a list", Policy, "path: ..\nread:\n  - .\n  -", 4, "empty value"),
        ("nothing in quotes", Policy, "path: ..\nnetwork: ['']", 2, "network has an empty value"),
        ("tilde alone", Policy, "path: ..\nread: [~]", 2, "quotes"),
        ("tilde alone where no path stands", Policy, "path: ..\npacks: [~]", 2, "packs has an empty value"),
        ("file without a map", Policy, "- path: ..", 1, "lines"),
        ("anchor and alias", Policy, "path: ..\nread: &a [.]\nwrite: *a", 2, "an anchor, &a,"),
        ("alias", Policy, "path: ..\nread: [*pem]", 2, "an alias, *pem,"),
        ("tag", Policy, "path: ..\nread: [!!binary Lg==]", 2, "a tag, !!binary,"),
        ("anchor after a lone tag", Policy, "path: ..\nread: [! &a ./x]", 2, "an anchor, &a,"),
        ("zero byte", Policy, "path: ..\nread: [\"/a\\0b\"]", 2, "zero"),
        ("second document", Policy, "path: ..\n---\npath: ..", 2, "second document"),
        ("broken third document", Policy, "path: ..\n---\npath: ..\n---\nread: [", 2, "second document"),
        ("line after added spaces", Policy, "path: ..\nread: [\n\"docs\"\n]", 3, "bare"),
        ("tab as indentation", Policy, "path: ..\nfiles:\n  /a:\n\t/b: b", 4, "a tab stands before the first word"),
        ("tab before a key", Policy, "path: ..\nread: [.]\n\twrite: [.]", 3, "a tab stands before the first word"),
        ("tab after a text", Policy, "path: ..\n\n\tread: [.]", 3, "a tab stands before the first word"),
        ("no space after a colon", Policy, "path: ..\nread:[~/r]", 2, "a space must follow the : after read"),
        ("no space after a colon before another key", Policy, "path: ..\nread:[~/r]\n\n# a\nwrite: [.]", 2, "a space must follow the : after read"),
        ("no space after the first colon", Policy, "path:..\nread: [.]", 1, "a space must follow the : after path"),
        ("no space after a colon in braces", Pack, "network: [{address: a.example.com,\n  login:{file: /a}}]", 2, "a space must follow the : after login"),
        ("key with no colon", Policy, "path: ..\nread\nwrite: [.]", 3, "not valid YAML"),
        ("address with a port before another mistake", Policy, "path: ..\nnetwork: [\n  nrk.no:443]\nread: a: b", 4, "not valid YAML"),
        ("path with a colon before another mistake", Policy, "path: ..\nread: [\n  ./a:b]\nwrite: x: y", 4, "not valid YAML"),
        ("lines that end in a carriage return alone", Policy, "path: ..\rread:[~/r]", 2, "a space must follow the : after read"),
        ("address with a port below a key with no colon", Policy, "path: ..\nnetwork\n  - nrk.no:443\nread: [.]", 4, "not valid YAML"),
        ("tab inside brackets before another mistake", Policy, "path: ..\nread: [./a,\n\t./b] ./c", 3, "not valid YAML"),
        ("no space after a colon before a text in braces", Pack, "network: [{address:a.example.com, via: A, allow: [GET /]}]", 1, "a space must follow the : after address"),
        ("no space after the colon of a command", Policy, "path: ..\noutside:\n  start-db:docker start\n  b: c", 3, "a space must follow the : after start-db"),
        ("command over two lines before another mistake", Policy, "path: ..\noutside:\n  start-db: docker run\n    postgres:alpine\n  b: c: d", 5, "not valid YAML"),
        ("command with the name of a key over two lines before another mistake", Policy, "path: ..\noutside:\n  git:\n    docker run\n    postgres:alpine\n  b: c: d", 6, "not valid YAML"),
        ("no space after the colon of the only command", Policy, "path: ..\noutside:\n  start-db:docker start", 3, "a space must follow the : after start-db"),
        ("command over two lines before a mistake as deep", Policy, "path: ..\noutside:\n  start-db: docker run\n    postgres:alpine\n    b: c", 5, "not valid YAML"),
        ("command over ever deeper lines before another mistake", Policy, "path: ..\noutside:\n  start-db: docker run\n    --rm\n      postgres:alpine\n  b: c: d", 6, "not valid YAML"),
        ("command over two lines with no colon after its name", Policy, "path: ..\noutside:\n  start-db docker run\n    postgres:alpine\n  b: c", 5, "not valid YAML"),
        ("no space after a colon on a line deeper than the next", Policy, "path: ..\noutside:\n    start-db:docker start\n  b: c", 3, "a space must follow the : after start-db"),
        ("no space after a colon in a file of one line", Policy, "path:..", 1, "a space must follow the : after path"),
        ("no space after the colon of an added header", Policy, "path: ..\nnetwork: [{address: a.example.com, via: A, allow: [GET /], login: {file: ~/a, key: a, adds: {X-A:b}}}]", 2, "a space must follow the : after X-A"),
        ("broken YAML", Policy, "path: ..\nread: [.]\nwrite: \"", 3, "YAML"),
        ("broken YAML before empty lines", Policy, "path: ..\nread: [.\n\n\n", 2, "YAML"),
        ("key indented too far", Policy, "# a\npath: ..\nread: [.]\n  write: [.]", 4, "YAML"),
        ("no path", Policy, "read: [.]", 1, "path"),
        ("nothing at all", Policy, "", 1, "path"),
        ("path as a bare name", Policy, "path: webshop", 1, "webshop"),
        ("path with a star", Policy, "path: ../*", 1, "*"),
        ("path from the start folder", Policy, "path: /a/${folder-as-name}", 1, "folder-as-name"),

        ("missing variable", Policy, "path: ..\nread: ['${env:MISSING}/prices']", 2, "MISSING"),
        ("empty variable", Policy, "path: ..\nread: ['${env:EMPTY}/prices']", 2, "EMPTY"),
        ("variable without a full path", Policy, "path: ..\nread: ['${env:WORD:-/a}']", 2, "WORD"),
        ("variable with a star", Policy, "path: ..\nread: ['${env:STAR}']", 2, "STAR"),
        ("variable inside a path", Policy, "path: ..\nread: ['/a/${env:SHARED}']", 2, "first"),
        ("variable grown to another name", Policy, "path: ..\nread: ['${env:SHARED}x']", 2, "follow"),
        ("variable in a value", Policy, "path: ..\nenv: ['A=${env:SHARED}']", 2, "paths"),
        ("unknown word", Policy, "path: ..\nread: ['/a/${repository}']", 2, "${"),
        ("worktree inside a path", Policy, "path: ..\nread: ['/a/${worktree}']", 2, "first"),
        ("worktree grown to another name", Policy, "path: ..\nwrite: ['${worktree}x']", 2, "follow"),
        ("path that leads out of the worktree", Policy, "path: ..\nwrite: ['${worktree}/../other']", 2, ".."),
        ("path in the worktree into a .git", Policy, "path: ..\nwrite: ['${worktree}/.git/hooks']", 2, ".git"),
        ("path in the worktree into a protected name", Policy, "path: ..\nwrite: ['${worktree}/.vscode/tasks.json']", 2, "bare name"),
        ("worktree as the path", Policy, "path: '${worktree}'", 1, "under write, read and exclude"),
        ("worktree with scripts", Policy, "path: ..\nscripts: ['${worktree}/scripts']", 2, "under write, read and exclude"),
        ("worktree in a pack", Pack, "read: [/a]\nwrite: ['${worktree}']", 2, "only a policy"),

        ("bare name under write", Policy, "path: ..\nwrite: [docs]", 2, "./docs"),
        ("bare name under read", Policy, "path: ..\nread: [.vscode]", 2, "bare"),
        ("name without ./", Policy, "path: ..\nread: [docs/a]", 2, "./"),
        ("path that leads out", Policy, "path: ..\nwrite: [./../other]", 2, ".."),
        ("another user's home", Policy, "path: ..\nread: [~root/a]", 2, "~"),
        ("bare .git", Policy, "path: ..\nwrite: [., .git]", 2, ".git"),
        ("path into a .git", Policy, "path: ..\nwrite:\n  - .\n  - /srv/a/.git/hooks", 4, ".git"),
        ("path in the home folder into a .git", Policy, "path: ..\nwrite: [~/r/.git/hooks]", 2, "~/r/.git/hooks leads"),
        ("default that is a .git", Policy, "path: ..\nwrite: ['${env:MISSING:-/a/.git/}']", 2, "${env:MISSING:-/a/.git/} leads"),
        ("bare _tenter", Policy, "path: ..\nwrite: [., _tenter]", 2, "nothing opens a _tenter for writing"),
        ("bare .tenter", Policy, "path: ..\nwrite: [., .tenter]", 2, "always closed"),
        ("path into a protected name", Policy, "path: ..\nwrite: [./.vscode/tasks.json]", 2, "bare name"),
        ("git commands without the pack", Policy, "path: ..\ngit: [add]\npacks: [go]", 2, "add git to the line packs"),
        ("git command that is unknown", Policy, "path: ..\npacks: [git]\ngit:\n  - add\n  - rebase", 5, "add, commit, rm, mv, restore, reset, checkout, switch, branch, tag, revert, cherry-pick, clean, merge, push and push-main"),
        ("git command that reaches out", Policy, "path: ..\npacks: [git]\ngit: [config]", 3, "outside the tent"),
        ("cache in a policy", Policy, "path: ..\nwrite: [.]\ncache: [~/a]", 3, "only a pack"),
        ("lock file in a policy", Policy, "path: ..\nwrite: [.]\nlock-files: [~/a]", 3, "only a pack"),

        ("login without via", Policy, "path: ..\nnetwork:\n  - nrk.no\n  - address: a.example.com\n    allow: [GET /]\n    login: {file: ~/a, key: a}", 6, "one of via and trust"),
        ("login without allow", Policy, "path: ..\nnetwork:\n  - address: a.example.com\n    via: A\n    login: {file: ~/a, key: a}", 5, "needs allow"),
        ("login with trust and without allow", Pack, "network:\n  - address: a.example.com\n    trust: A\n    login: {file: ~/a, key: a}", 4, "needs allow"),
        ("login alone", Pack, "network:\n  - address: a.example.com\n    login: {file: ~/a, key: a}", 3, "needs allow"),
        ("allow alone in a pack", Pack, "network:\n  - address: a.example.com\n    allow: [GET /]", 3, "needs via"),
        ("via without allow", Pack, "network: [{address: a.example.com, via: A}]", 1, "needs allow"),
        ("trust alone", Pack, "network:\n  - address: a.example.com\n    trust: A", 3, "needs login"),
        ("trust and allow without login", Pack, "network:\n  - address: a.example.com\n    allow: [GET /]\n    trust: A", 4, "needs login"),
        ("trust and via with all else", Pack, "network:\n  - address: a.example.com\n    via: A\n    trust: B\n    allow: [GET /]\n    login: {file: ~/a, key: a}", 4, "cannot stand together"),
        ("trust and via without login", Pack, "network:\n  - address: a.example.com\n    via: A\n    trust: B\n    allow: [GET /]", 4, "cannot stand together"),
        ("address alone in a map", Pack, "network: [{address: a.example.com}]", 1, "written alone"),
        ("rules without an address", Pack, "network: [{via: A, allow: [GET /]}]", 1, "address line"),
        ("variable tenter sets under via", Pack, "network: [{address: a.example.com, via: HTTP_PROXY, allow: [GET /]}]", 1, "sets HTTP_PROXY"),
        ("variable tenter sets under trust", Pack, "network:\n  - address: a.example.com\n    trust: PATH", 3, "sets PATH"),
        ("no request under allow", Pack, "network: [{address: a.example.com, via: A, allow: []}]", 1, "lists no request"),
        ("false key", Policy, "path: ..\nenv: ['KEY=${false-key}']", 2, "a line under files"),
        ("address of via", Policy, "path: ..\nenv: ['URL=${via:A}/v1']", 2, "a line under files"),
        ("address without a dot", Policy, "path: ..\nnetwork: [com]", 2, "com is not an address with a dot in it"),
        ("address that is a number", Policy, "path: ..\nnetwork: [nrk.no, 127.1]", 2, "ends in a number"),
        ("address as a link", Policy, "path: ..\nnetwork: [https://nrk.no]", 2, "holds https://, which is no part of an address: write nrk.no"),
        ("address as a link without encryption", Policy, "path: ..\nnetwork: ['http://nrk.no/a']", 2, ": write nrk.no:80"),
        ("address with a path", Policy, "path: ..\nnetwork: ['nrk.no/r?u=https://b.no']", 2, "holds a /, and what follows the name is no part of an address: write nrk.no"),
        ("address with a question mark", Policy, "path: ..\nnetwork: ['nrk.no?u=https://b.no']", 2, "holds a ?, and what follows the name is no part of an address: write nrk.no"),
        ("address with a star", Policy, "path: ..\nnetwork: ['*.nrk.no']", 2, "covers all names below it without one: write nrk.no"),
        ("address with rules and a star", Pack, "network: [{address: '*.example.com'}]", 1, "rules hold for one address alone: write a name such as"),
        ("address with a dot at the end", Policy, "path: ..\nnetwork: ['nrk.no.:8443']", 2, "a dot at the end of the name: write nrk.no:8443"),
        ("address with a letter outside ASCII", Policy, "path: ..\nnetwork: [blåbær.no]", 2, "holds å, which is not ASCII: write the name in its form with xn--"),
        ("address with a space", Policy, "path: ..\nnetwork: [nrk .no]", 2, "each part between the dots"),
        ("every address in a list", Policy, "path: ..\nnetwork: [all]", 2, "without a list, as network: all"),
        ("port out of range", Policy, "path: ..\nnetwork: ['nrk.no:65536']", 2, "port"),
        ("port with a sign", Policy, "path: ..\nnetwork: ['nrk.no:+443']", 2, "port"),

        ("program as a path", Policy, "path: ..\ncommands: [/usr/bin/go]", 2, "commands"),
        ("pack as a path", Policy, "path: ..\npacks: [../go]", 2, "pack"),
        ("variable tenter sets", Policy, "path: ..\nenv: [PATH=/a]", 2, "PATH"),
        ("file from elsewhere", Policy, "path: ..\nfiles:\n  /etc/a: ../a", 3, "../a"),

        ("limit on memory without a unit", Policy, "path: ..\nmemory: 8", 2, "the unit M or G, as in memory: 8G, and not 8"),
        ("limit on memory in another unit", Policy, "path: ..\nmemory: 512K", 2, "as in memory: 8G, and not 512K"),
        ("limit on memory in a unit of two letters", Policy, "path: ..\nmemory: 8GB", 2, "and not 8GB"),
        ("limit on memory in small letters", Policy, "path: ..\nmemory: 8g", 2, "and not 8g"),
        ("limit on memory with a fraction", Policy, "path: ..\nmemory: 1.5G", 2, "and not 1.5G"),
        ("limit on memory of nothing", Policy, "path: ..\nmemory: 0G", 2, "a whole number above 0"),
        ("limit on memory with a sign", Policy, "path: ..\nmemory: +8G", 2, "and not +8G"),
        ("limit on memory that no machine has", Policy, "path: ..\nmemory: 99999999999G", 2, "and not 99999999999G"),
        ("limit on memory as a list", Policy, "path: ..\nmemory: [8G]", 2, "memory takes a text"),
        ("limit on memory in a pack", Pack, "memory: 8G", 1, "only the policy can have a memory line, not a pack"),

        ("commands for outside as a list", Policy, "path: ..\noutside: [docker start testdb]", 2, "a command each"),
        ("command for outside with a wrong name", Policy, "path: ..\noutside:\n  a/b: c", 3, "cannot be the name"),
        ("command for outside in the place of tenter", Pack, "outside:\n  tenter: b", 2, "the place of tenter itself"),
        ("command for outside that says nothing", Pack, "outside:\n  a: ' '", 2, "needs a command"),
        ("command for outside by a relative path", Pack, "outside:\n  a: ./b", 2, "full path"),
        ("command for outside with a variable", Pack, "outside:\n  a: b ${env:C}", 2, "without a shell"),
        ("command for outside with quotes", Pack, "outside:\n  a: b 'c d'", 2, "without a shell, so quotes and backslashes would"),
        ("old form of a doorman", Pack, "outside:\n  a: {run: b -c, arguments: any}", 2, "write it as a: {doorman: b -c}"),
        ("old form of a doorman with a comma", Policy, "path: ..\noutside:\n  a:\n    run: b c,d\n    arguments: any", 4, "write it as a: {doorman: 'b c,d'}"),
        ("old form of a fixed command", Pack, "outside:\n  a: {run: b c}", 2, "write it as a: b c"),
        ("old form without a program", Pack, "outside:\n  a: {arguments: any}", 2, "write it as a: {doorman: my-doorman}"),
        ("old form with some arguments", Pack, "outside:\n  a: {run: b, arguments: some}", 2, "write it as a: {doorman: b}"),
        ("old form for git", Policy, "path: ..\noutside:\n  git: {run: my-git, arguments: any}", 3, "write it as git: {doorman: my-git}, which takes the place of tenter's git door, or give it another name, which keeps that door"),
        ("command for outside with an unknown key", Pack, "outside:\n  a: {doorman: b, folder: c}", 2, "unknown key folder in the command a: tenter knows doorman"),
        ("fixed command for git", Policy, "path: ..\noutside:\n  git: my-git", 3, "write it as git: {doorman: my-git-doorman}"),

        ("path in a pack", Pack, "read: [/a]\npath: ..", 2, "path"),
        ("pack in a pack", Pack, "packs: [go]", 1, "packs"),
        ("git commands in a pack", Pack, "commands: [git]\ngit: [add]", 2, "only the policy"),
        ("relative path in a pack", Pack, "read: [./a]", 1, "relative"),
        ("protected name in a pack", Pack, "write: [.vscode]", 1, "protects"),
        ("protected name as a cache", Pack, "cache: [.vscode]", 1, "protects"),
        ("cache in a .git", Pack, "read: [/a]\ncache: [/a/.git/b]", 2, ".git"),
        ("lock files with a star", Pack, "cache: [~/a/b]\nlock-files: [~/a/c*]", 2, "must name one file"),
        ("lock file as a folder", Pack, "cache: [~/a/b]\nlock-files: [~/a/c/]", 2, "must name one file"),
        ("lock file beside no cache", Pack, "cache: [~/a/b]\nlock-files:\n  - ~/a/c\n  - ~/c", 4, "beside a folder"),
        ("lock file beside a cache with a star", Pack, "lock-files: [~/a/c]\ncache: [~/a/b*]", 1, "beside a folder"),
        ("lock file that is only a variable", Pack, "cache: ['${env:A}']\nlock-files: ['${env:B}']", 2, "beside a folder"),
        ("every address in a pack", Pack, "network: all", 1, "every address"),
    ];
    for (name, sort, content, line, reason) in cases {
        check_refused(name, sort, content.as_bytes(), line, reason);
    }

    // Each is an address with rules on line 2, with its one request and what stands under its login, if anything.
    let entries = [
        ("CONNECT", "CONNECT /", "", "never let through"),
        ("TRACE", "TRACE /", "", "never let through"),
        ("star in a part", "GET /a*", "", "one whole part"),
        ("method alone", "GET", "", "a path"),
        ("encoded sign", "GET /a%2Fb", "", "a path"),
        ("backslash", "GET /a\\b", "", "or backslash can"),
        ("dots", "GET /a/../b", "", "..,"),
        ("two dots before a semicolon", "GET /v1/..;/x", "", "before a ;"),
        ("dot before a parameter", "GET /v1/.;a=b/x", "", "before a ;"),
        ("nothing before a semicolon", "GET /;x", "", "before a ;"),
        ("renewing a key without an end", "GET /", "file: ~/a, key: a, renew: b", "needs expires"),
        ("renewing with nothing", "GET /", "file: ~/a, key: a, expires: b, renew: ' '", "needs a command"),
        ("renewing with a relative path", "GET /", "file: ~/a, key: a, expires: b, renew: ./b c", "full path"),
        ("renewing with a variable", "GET /", "file: ~/a, key: a, expires: b, renew: 'b ${env:C}'", "without a shell"),
        ("login file as a bare name", "GET /", "file: login.json, key: a", "./login.json"),
        ("login file with a star", "GET /", "file: ~/*.json, key: a", "~/*.json must name one file"),
        ("login without a key", "GET /", "file: ~/a", "both file and key"),
        ("key with an empty name", "GET /", "file: ~/a, key: a..b", "one dot"),
        ("key in Host", "GET /", "file: ~/a, key: a, header: host", "Host"),
        ("added header that frames", "GET /", "file: ~/a, key: a, adds: {content-length: b}", "Content-Length"),
        ("added header of the key", "GET /", "file: ~/a, key: a, adds: {authorization: b}", "gets the key"),
        ("added header given twice", "GET /", "file: ~/a, key: a, adds: {X-A: b, x-a: c}", "twice"),
    ];
    for (name, request, login, reason) in entries {
        let login = if login.is_empty() { String::new() } else { format!(", login: {{{login}}}") };
        let content = format!("path: ..\nnetwork: [{{address: a.example.com, via: A, allow: ['{request}']{login}}}]");
        check_refused(name, Policy, content.as_bytes(), 2, reason);
    }
}

#[test]
fn judges_hosts_ports_and_paths_as_the_example_says() {
    let example: Value = serde_json::from_str(RULES).unwrap();
    let listed = |pointer: &str| -> Vec<&str> {
        let list = example.pointer(pointer).and_then(Value::as_array).unwrap();
        list.iter().map(|text| text.as_str().unwrap()).collect()
    };
    let port = u16::try_from(example["default_port"].as_u64().unwrap()).unwrap();

    let host_line = |host: &str| format!("path: ..\nnetwork: ['{host}']");
    for host in listed("/hosts/accepted") {
        let policy = read_policy(FILE, host_line(host).as_bytes()).expect(host);
        assert_eq!(policy.lines.network, [address(2, host, port)], "{host}");
    }
    for host in listed("/hosts/refused") {
        check_refused(host, Sort::Policy, host_line(host).as_bytes(), 2, "");
    }

    let path_line = |path: &str| {
        format!("path: ..\nnetwork: [{{address: a.example.com, via: A, allow: ['GET {path}']}}]")
    };
    for path in listed("/paths/clear") {
        let policy = read_policy(FILE, path_line(path).as_bytes()).expect(path);
        assert_eq!(policy.lines.entries[0].allow[0].path, path);
    }
    for path in listed("/paths/ambiguous") {
        check_refused(path, Sort::Policy, path_line(path).as_bytes(), 2, "");
    }
}

#[test]
fn refuses_text_that_readers_of_yaml_take_in_different_ways() {
    // A reader that ends the line at the sign takes what follows it for a line of the policy.
    for sign in [
        '\0', '\u{7}', '\u{1b}', '\u{7f}', '\u{85}', '\u{9f}', '\u{2028}', '\u{2029}', '\u{feff}',
        '\u{fffe}',
    ] {
        let name = format!("U+{:04X}", u32::from(sign));
        let content = format!("path: ..\n# a{sign}exclude: [.env]\nread: [.]");
        check_refused(&name, Sort::Policy, content.as_bytes(), 2, &name);
        check_refused(&name, Sort::Pack, content.as_bytes(), 2, &name);
    }
    let utf_16: Vec<u8> = "\u{feff}path: .."
        .encode_utf16()
        .flat_map(u16::to_le_bytes)
        .collect();
    check_refused("UTF-16", Sort::Policy, &utf_16, 1, "save the file as UTF-8");
    let broken = b"path: ..\nread: [\"\xff\"]";
    check_refused("not UTF-8", Sort::Policy, broken, 2, "not UTF-8");

    let usual = "\u{feff}path: ..\r\nread: [./æ,\t\"./\\L\"]\r\n";
    let policy = read_policy(FILE, usual.as_bytes()).unwrap();
    let read: Vec<&str> = policy.lines.read.iter().map(|line| &*line.text).collect();
    assert_eq!(read, ["./æ", "./\u{2028}"]);

    // Each lists the one path ./a under read.
    let spaced = [
        ("lone tag", "path: ..\nread: [! ./a]"),
        ("closed at the key", "path: ..\nread: [\n  \"./a\"\n]"),
        (
            "empty list closed at the key",
            "path: ..\nread: [./a]\nwrite: [\n]",
        ),
        ("unquoted at the key", "path: ..\nread: [\n./a\n]"),
        ("indented with tabs", "path: ..\nread: [\n\t\"./a\"\n\t]"),
        ("quoted text goes on", "path: ..\r\nread: [\"./\\\r\na\"]"),
        (
            "quoted text goes on after a tab",
            "path: ..\nread: ['./a', \"./\\\n\ta\"]",
        ),
        (
            "comments without a space",
            "path: ..\nread: [# æ\n./a,# ø\n]# å",
        ),
    ];
    for (name, content) in spaced {
        let policy = read_policy(FILE, content.as_bytes()).expect(name);
        let mut read: Vec<&str> = policy.lines.read.iter().map(|line| &*line.text).collect();
        read.dedup();
        assert_eq!(read, ["./a"], "{name}");
    }

    let nested = "path: ..\nnetwork:\n  - address: a.example.com\n    via: A\n    allow: [\n\"GET /\"\n    ]";
    let policy = read_policy(FILE, nested.as_bytes()).unwrap();
    assert_eq!(policy.lines.entries[0].allow[0].path, "/");
}

#[test]
fn makes_typed_lines_of_a_policy() {
    let content = r#"path: ${env:MISSING:-..}
packs: [go, my-pack]
write: [., .vscode, ~/.claude, "${worktree}", "${worktree}//docs/"]
read:
  - ${env:SHARED}/prices
  - "${env:EMPTY:-~/shared}/prices"
exclude: [.env, "*.pem", private/, ./a//b/]
scripts: [./scripts]
commands: [git, "[", true]
network: [NRK.no, "example.com:8443"]
env: [EDITOR, "A=b=${folder-as-name}"]
files:
  ~/.example/login.json: login/./a.json
sockets: ["${env:SHARED}/service"]
outside:
  start-db: docker  start testdb
  queue: {doorman: /opt/my-queue}
"#;
    let policy = read_policy(FILE, content.as_bytes()).unwrap();
    let lines = &policy.lines;

    let mut all = path_lines(lines);
    all.insert(0, &policy.path);
    let paths: Vec<(usize, Path)> = all
        .into_iter()
        .map(|line| (line.position.line, resolve(line).unwrap()))
        .collect();
    let want = [
        (1, PathForm::Relative, "..", false),
        (3, PathForm::Relative, ".", false),
        (3, PathForm::Bare, ".vscode", false),
        (3, PathForm::Full, "/home/me/.claude", false),
        (3, PathForm::Worktree, ".", false),
        (3, PathForm::Worktree, "docs", true),
        (5, PathForm::Full, "/data/prices", false),
        (6, PathForm::Full, "/home/me/shared/prices", false),
        (7, PathForm::Bare, ".env", false),
        (7, PathForm::Bare, "*.pem", false),
        (7, PathForm::Bare, "private", true),
        (7, PathForm::Relative, "a/b", true),
        (8, PathForm::Relative, "scripts", false),
        (14, PathForm::Full, "/data/service", false),
        (13, PathForm::Full, "/home/me/.example/login.json", false),
    ]
    .map(|(line, form, text, is_folder)| {
        let text = text.into();
        let path = Path {
            form,
            text,
            is_folder,
        };
        (line, path)
    });
    assert_eq!(paths, want);

    let name = |line, text: &str| Name {
        position: at(line),
        text: text.to_owned(),
    };
    assert_eq!(policy.packs, [name(2, "go"), name(2, "my-pack")]);
    let commands = [name(9, "git"), name(9, "["), name(9, "true")];
    assert_eq!(lines.commands, commands);
    let hosts = [address(10, "nrk.no", 443), address(10, "example.com", 8443)];
    assert_eq!(lines.network, hosts);
    let variable = |name: &str, value: Option<&str>| Variable {
        position: at(11),
        name: name.to_owned(),
        value: value.map(str::to_owned),
    };
    let variables = [
        variable("EDITOR", None),
        variable("A", Some("b=${folder-as-name}")),
    ];
    assert_eq!(lines.env, variables);
    let outside = |line, name: &str, words: &[&str], takes_arguments| OutsideLine {
        position: at(line),
        name: name.to_owned(),
        words: texts(words),
        takes_arguments,
    };
    let commands = [
        outside(16, "start-db", &["docker", "start", "testdb"], false),
        outside(17, "queue", &["/opt/my-queue"], true),
    ];
    assert_eq!(lines.outside, commands);
    assert_eq!(lines.files[0].source, "login/a.json");
    assert_eq!(lines.every_address, None);

    assert_eq!(policy.memory, None);

    let open = read_policy(FILE, b"path: /a\nnetwork: all").unwrap();
    assert_eq!(open.lines.every_address, Some(at(2)));
    for (written, mebibytes) in [("500M", 500), ("8G", 8192), ("'1G'", 1024)] {
        let content = format!("path: /a\nmemory: {written}");
        let limited = read_policy(FILE, content.as_bytes()).unwrap();
        let position = at(2);
        let want = Memory {
            position,
            mebibytes,
        };
        assert_eq!(limited.memory, Some(want), "{written}");
    }
}

/// The name of a case, a policy, the packs put in it, what the policy becomes, and the lines that came.
type PacksAdded = (
    &'static str,
    &'static str,
    &'static [&'static str],
    &'static str,
    &'static [&'static str],
);

#[test]
fn adds_one_value_and_keeps_every_other_byte() {
    // Each is a policy, the key and the value, and what the policy becomes. There is nothing when it stays as it is.
    let cases = [
        (
            "list on one line",
            "path: ..\nnetwork: [ nrk.no ] # news\nread: [/a]\n",
            ("network", "nuget.org"),
            Some("path: ..\nnetwork: [ nrk.no, nuget.org ] # news\nread: [/a]\n"),
        ),
        (
            "empty list",
            "read: []\npath: ..\n",
            ("read", "/a b"),
            Some("read: ['/a b']\npath: ..\n"),
        ),
        (
            "list in brackets over several lines",
            "path: ..\nread: [\n  /å, # first\n  \"/b\", # last\n]\n",
            ("read", "/c"),
            Some("path: ..\nread: [\n  /å, # first\n  \"/b\", /c, # last\n]\n"),
        ),
        (
            "list with a line for each",
            "path: ..\nread:\n  - /a\n  # between\n  - /b # why\n\n# the rest\nenv: [X]\n",
            ("read", "/c"),
            Some(
                "path: ..\nread:\n  - /a\n  # between\n  - /b # why\n  - /c\n\n# the rest\nenv: [X]\n",
            ),
        ),
        (
            "address with rules last",
            "path: ..\nnetwork:\n- address: a.example\n  via: A_URL\n  allow: [GET /]\nenv: [X]\n",
            ("network", "nuget.org"),
            Some(
                "path: ..\nnetwork:\n- address: a.example\n  via: A_URL\n  allow: [GET /]\n- nuget.org\nenv: [X]\n",
            ),
        ),
        (
            "no such key",
            "path: ..\n# the end\n",
            ("commands", "jq"),
            Some("path: ..\n# the end\ncommands: [jq]\n"),
        ),
        (
            "no end of the last line",
            "path: ..\nread:\n  - /a",
            ("read", "/b"),
            Some("path: ..\nread:\n  - /a\n  - /b"),
        ),
        (
            "no such key and no end of the last line",
            "path: ..",
            ("write", "/a"),
            Some("path: ..\nwrite: [/a]\n"),
        ),
        (
            "ends of lines from Windows",
            "\u{feff}path: ..\r\nread:\r\n- /a\r\n",
            ("read", "/b"),
            Some("\u{feff}path: ..\r\nread:\r\n- /a\r\n- /b\r\n"),
        ),
        (
            "no list under the key",
            "path: ..\nnetwork: all\n",
            ("network", "nuget.org"),
            None,
        ),
        (
            "whole policy in braces",
            "{path: ..}\n",
            ("read", "/a"),
            None,
        ),
        (
            "last line that takes in a further one",
            "path: |\n  ..\n",
            ("network", "a: b"),
            None,
        ),
    ];
    for (name, old, (key, value), want) in cases {
        let new = add_value(old.as_bytes(), key, value);
        let new = new.map(|new| String::from_utf8(new).unwrap());
        assert_eq!(new.as_deref(), want, "{name}");
    }

    let of_packs: [PacksAdded; 7] = [
        (
            "line git before the pack for git, which is named last",
            "path: ..\npacks: []\ngit: [add]\n",
            &["claude", "git"],
            "path: ..\npacks: [git, claude]\ngit: [add]\n",
            &["packs: [git]", "packs: [claude]"],
        ),
        (
            "git and a pack of the user's own",
            "path: .. # here\npacks:   []\n# git: [add]\nread: [/a]\n",
            &["git", "my-pack"],
            "path: .. # here\npacks:   [git, my-pack]\n# git: [add]\nread: [/a]\ngit: [add, commit]\n",
            &["packs: [git]", "packs: [my-pack]", "git: [add, commit]"],
        ),
        (
            "git without its line",
            "packs:\n- git # mine\npath: ..\n",
            &["git"],
            "packs:\n- git # mine\npath: ..\ngit: [add, commit]\n",
            &["git: [add, commit]"],
        ),
        (
            "another pack beside git without its line",
            "path: ..\npacks: [git]\n",
            &["go"],
            "path: ..\npacks: [git, go]\n",
            &["packs: [go]"],
        ),
        (
            "empty line git",
            "path: ..\npacks: [git]\ngit: []\n",
            &["git"],
            "path: ..\npacks: [git]\ngit: []\n",
            &[],
        ),
        (
            "line git without the pack",
            "path: ..\ngit: [rm]\n",
            &["git"],
            "path: ..\ngit: [rm]\npacks: [git]\n",
            &["packs: [git]"],
        ),
        (
            "no packs",
            "path: ..",
            &["claude"],
            "path: ..\npacks: [claude]\n",
            &["packs: [claude]"],
        ),
    ];
    for (name, old, packs, want, lines) in of_packs {
        let added = add_packs(old.as_bytes(), packs).unwrap();
        assert_eq!(String::from_utf8(added.content).unwrap(), want, "{name}");
        assert_eq!(added.lines, lines, "{name}");
        read_policy(FILE, want.as_bytes()).unwrap();
    }
    // The pack would fit in the braces, but the line for its commands would not.
    let in_braces = b"{path: .., packs: [go]}\n";
    assert_eq!(add_packs(in_braces, &["git"]), None);
    let policy = read_policy(FILE, in_braces).unwrap();
    assert_eq!(
        lines_with_packs(&policy, &["git"]),
        ["packs: [go, git]", "git: [add, commit]"]
    );
}

/// Returns the address that a line of the file names.
fn address(line: usize, host: &str, port: u16) -> Address {
    Address {
        position: at(line),
        host: host.to_owned(),
        port: port.try_into().unwrap(),
    }
}

#[test]
fn makes_typed_lines_of_addresses_with_rules() {
    let content = "network:
  - nrk.no
  - address: API.example.com
    via: API_URL
    allow: [POST /v1/run, GET /v1/items/*/content]
  - address: login.example.com:8443
    via: LOGIN_URL
    allow: [GET /]
    login:
      file: ~/.example/login.json
      key: tokens.access
      header: x-goog-api-key
      adds: {x-account: tokens.account}
  - {address: plain.example.com, trust: SSL_CERT_FILE, allow: [GET /], login: {file: /a, key: b, expires: c.d, renew: tool  -p ok}}
";
    let lines = read_pack(FILE, content.as_bytes()).unwrap();
    assert_eq!(lines.network, [address(2, "nrk.no", 443)]);

    let request = |method: &str, path: &str| Request {
        method: method.to_owned(),
        path: path.to_owned(),
    };
    let file = |line, text: &str| PathLine {
        position: at(line),
        key: Key::File,
        text: text.to_owned(),
        is_in_pack: true,
    };
    let want = [
        Entry {
            address: address(3, "api.example.com", 443),
            variable: Some("API_URL".to_owned()),
            trust: None,
            allow: vec![
                request("POST", "/v1/run"),
                request("GET", "/v1/items/*/content"),
            ],
            login: None,
        },
        Entry {
            address: address(6, "login.example.com", 8443),
            variable: Some("LOGIN_URL".to_owned()),
            trust: None,
            allow: vec![request("GET", "/")],
            login: Some(Login {
                file: file(10, "~/.example/login.json"),
                key: texts(&["tokens", "access"]),
                header: "X-Goog-Api-Key".to_owned(),
                adds: vec![AddedHeader {
                    name: "X-Account".to_owned(),
                    field: texts(&["tokens", "account"]),
                }],
                expires: None,
                renew: None,
            }),
        },
        Entry {
            address: address(14, "plain.example.com", 443),
            variable: None,
            trust: Some("SSL_CERT_FILE".to_owned()),
            allow: vec![request("GET", "/")],
            login: Some(Login {
                file: file(14, "/a"),
                key: texts(&["b"]),
                header: "Authorization".to_owned(),
                adds: Vec::new(),
                expires: Some(texts(&["c", "d"])),
                renew: Some(texts(&["tool", "-p", "ok"])),
            }),
        },
    ];
    assert_eq!(lines.entries, want);
}
