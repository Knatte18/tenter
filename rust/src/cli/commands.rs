//! The one table of the commands of `tenter`, with their options and what is said about each.

use std::ffi::OsString;
use std::path::PathBuf;

use clap::builder::{OsStringValueParser, TypedValueParser};
use clap::{ArgAction, Args, Parser, Subcommand, ValueHint};

/// The commands that are done in a tent, for the agent there, and nowhere else.
pub const FOR_TENTS: [&str; 2] = ["ask", "outside"];

/// A command line of `tenter`, which begins with the name of the program.
#[derive(Debug, Parser)]
#[command(
    name = "tenter",
    version = env!("TENTER_VERSION"),
    about = "run a program in a tent, where it sees only what a policy opens",
    long_about = "tenter runs a program on Linux in a tent, where it sees only what a policy opens.",
    after_help = "tenter <command> --help says more about a command.
tenter help index lists every command with its arguments and options.",
    args_override_self = true,
    arg_required_else_help = false,
    subcommand_value_name = "command",
    disable_help_flag = true,
    disable_help_subcommand = true,
    disable_version_flag = true
)]
pub struct CommandLine {
    #[command(subcommand)]
    pub command: Command,
    #[arg(short, long, action = ArgAction::HelpLong, global = true, help = "print this help")]
    pub help: Option<bool>,
    #[arg(long, action = ArgAction::Version, help = "print the version of tenter")]
    pub version: Option<bool>,
}

/// A command, with what it got on the command line.
#[derive(Debug, Subcommand)]
pub enum Command {
    #[command(
        about = "make a first policy in the folder",
        long_about = "Makes a first policy in the folder.
The policy is the file _tenter/policy.yaml, which says what the tents of the project open.
Without a folder, it is made in the one you stand in.
A folder that already has a _tenter is left as it is.
This page explains every key of a policy, such as commands for programs and network for addresses:
https://github.com/Knatte18/tenter/blob/main/docs/design/packs.md",
        after_help = "Examples:
  tenter init
  tenter init ./shop"
    )]
    Init {
        #[arg(
            value_name = "folder",
            value_hint = ValueHint::DirPath,
            value_parser = filled("name a folder, as in ./shop").map(PathBuf::from),
            help = "the folder of the project"
        )]
        folder: Option<PathBuf>,
    },
    #[command(
        about = "put packs into the policy",
        long_about = "Puts packs into the policy.
The policy is that of the camp that covers the folder you stand in.
Without such a camp, it is the one that tenter up would start a camp from.
A pack is one that tenter ships, such as go, or one of your own in _tenter/packs.
tenter add git also writes the line git: [add, commit], which lets an agent commit, when there is no line git.
What the policy says already stays as it is, comments included, and each line that is added is printed.
Read the policy before tenter up or the next tent: a change holds from the next tent.",
        after_help = "Examples:
  tenter add git
  tenter add claude git go"
    )]
    Add {
        #[arg(
            value_name = "pack",
            value_hint = ValueHint::Other,
            value_parser = filled("name a pack, as in tenter add git"),
            required = true,
            help = "the packs to put in"
        )]
        packs: Vec<OsString>,
    },
    #[command(
        about = "start the camp of the project in the folder",
        long_about = "Starts the camp of the project in the folder.
The folder is a _tenter folder, or one that holds a _tenter folder.
Without a folder, it is the one that the variable TENTER_CONFIG_DIR names, or else the one you stand in.
A camp that is already started gets a new camp daemon, and its tents live on.
When nothing has changed and only its door process has ended, it keeps the daemon and gets a new door process.
It also copies the shipped packs in use to _tenter/packs, and replaces an older copy that nobody has changed.
tenter up asks before it lets the tents use a login, have a command run outside or push to an address,
when that is new or changed.
A yes lasts until tenter down.
The exit code is 3 when it must ask and there is no terminal to ask in, and 125 when it fails for another reason.",
        after_help = "Examples:
  tenter up
  tenter up ./shop"
    )]
    Up {
        #[arg(
            value_name = "folder",
            value_hint = ValueHint::DirPath,
            value_parser = filled("name a folder, as in ./shop").map(PathBuf::from),
            help = "the folder of the project"
        )]
        folder: Option<PathBuf>,
        #[arg(
            long,
            help = "agree to the logins, commands and addresses it shows, without asking"
        )]
        yes: bool,
    },
    #[command(
        about = "run the program in a new tent",
        long_about = "Runs the program in a new tent.
The program starts in the folder you stand in, which the camp must cover.
tenter run first copies a shipped pack in use that is missing in _tenter/packs.
Everything after the program's name goes to the program, also --help.
The exit code is the program's own, or 128 and the signal's number when a signal ended it.
It is 125 when tenter could not start the program.",
        after_help = "Examples:
  tenter run bash
  tenter run --write ./docs claude --resume
  tenter run --without claude dotnet test",
        override_usage = "tenter run [OPTIONS] <program> [argument]..."
    )]
    Run {
        #[arg(
            long,
            value_name = "folder",
            value_hint = ValueHint::DirPath,
            value_parser = filled("name a folder, as in --write ./docs").map(PathBuf::from),
            allow_hyphen_values = true,
            help = "let the program change only this folder of the project; can be given several times"
        )]
        write: Vec<PathBuf>,
        #[command(flatten)]
        left_out: LeftOut,
        #[arg(
            long,
            value_name = "text",
            value_hint = ValueHint::Other,
            value_parser = filled("name a text, as in --label review"),
            allow_hyphen_values = true,
            help = "tell the commands that run outside for this tent, in TENTER_LABEL, what it is for"
        )]
        label: Option<OsString>,
        #[arg(
            value_name = "program",
            value_hint = ValueHint::CommandWithArguments,
            trailing_var_arg = true,
            help = "the program, and then everything that goes to it"
        )]
        program: Vec<OsString>,
    },
    #[command(
        about = "run the program once in a looser tent, and propose a pack for it",
        long_about = "Runs the program once in a looser tent, and proposes a pack for it.
In that one tent, the program can read all of /usr and reach every address on the internet.
All else is as in tenter run, but the tent has no login, no command under outside and no git door.
The pack holds what the program used and the tents of the camp do not open.
It is printed and kept in .tenter/learned, and no policy and no pack is changed.
Read it before you use it: the program decides what it uses.
This needs strace, which watches the program.",
        after_help = "Examples:
  tenter learn cargo build
  tenter learn npm install",
        override_usage = "tenter learn <program> [argument]..."
    )]
    Learn {
        #[arg(
            value_name = "program",
            value_hint = ValueHint::CommandWithArguments,
            trailing_var_arg = true,
            help = "the program, and then everything that goes to it"
        )]
        program: Vec<OsString>,
    },
    #[command(
        about = "show all that a tent started here would open, or whether one path is open and why",
        long_about = "Shows all that a tent started here would open, or whether one path is open and why.
It makes no tent and changes nothing.",
        after_help = "Examples:
  tenter show
  tenter show .env
  tenter show --without claude"
    )]
    Show {
        #[arg(
            value_name = "path",
            value_hint = ValueHint::AnyPath,
            value_parser = filled("name a path, as in .env").map(PathBuf::from),
            help = "the one path to tell about"
        )]
        path: Option<PathBuf>,
        #[command(flatten)]
        left_out: LeftOut,
    },
    #[command(
        about = "list the running tents of this camp",
        long_about = "Lists the running tents of this camp.
The camp is the one that covers the folder you stand in.
Each line has the program, its folder, when it started, the process number of its tenter run or tenter learn,
and the packs of the policy that the tent was started without.",
        after_help = "Examples:
  tenter list"
    )]
    List,
    #[command(
        about = "list all your camps",
        long_about = "Lists all your camps.
It lists the same camps from any folder.",
        after_help = "Examples:
  tenter camps
  tenter camps --json"
    )]
    Camps {
        #[arg(long, help = "print the camps as JSON, for a program to read")]
        json: bool,
    },
    #[command(
        about = "show what the tents asked the network for",
        long_about = "Shows what the tents asked the network for.
The tents are those of the camp that covers the folder you stand in.",
        after_help = "Examples:
  tenter log
  tenter log --refused"
    )]
    Log {
        #[arg(
            long,
            help = "show only the refused addresses, each once, with the line of the policy that would open it, if any"
        )]
        refused: bool,
    },
    #[command(
        about = "ask from inside a tent for one line more in the policy",
        long_about = "Asks from inside a tent for one line more in the policy.
An agent runs it in its tent. Nothing opens until someone outside says yes with tenter approve,
and the change holds from the next tent.
The key and the value are network and one address, commands and one program, or read or write and one full path.
The reason says why the line is needed. It is one argument, so put it in quotes.",
        after_help = "Examples:
  tenter ask network nuget.org 'dotnet restore fetches packages from there'
  tenter ask read /usr/share/dict 'the tests look words up there'",
        override_usage = "tenter ask <key> <value> <reason>"
    )]
    Ask {
        #[arg(
            value_name = "proposal",
            value_hint = ValueHint::Other,
            trailing_var_arg = true,
            help = "the key network, commands, read or write, then the value and the reason"
        )]
        proposal: Vec<OsString>,
    },
    #[command(
        about = "run from inside a tent a command that the policy lists under outside",
        long_about = "Runs from inside a tent a command that the policy lists under outside.
An agent runs it in its tent, and the command runs outside, with all the rights of the user.
In the tent, /etc/tenter names the commands it has.
The name alone does the same there, as start-db for tenter outside start-db. Only git keeps its own meaning.
Everything after the name goes to the command, which must be listed as a doorman to take it.
Input, output and errors pass as they come, and the exit code is the command's own.
It is 125 when tenter did not run the command or cut it off.
A call takes all input, also when the command reads none: in a loop that reads a list, end it with < /dev/null.
The command starts in the folder you stand in, and is stopped when tenter outside is.",
        after_help = "Examples:
  tenter outside start-db
  tenter outside queue add nightly",
        override_usage = "tenter outside <name> [argument]..."
    )]
    Outside {
        #[arg(
            value_name = "name",
            value_hint = ValueHint::Other,
            trailing_var_arg = true,
            help = "the name of the command, and then everything that goes to it"
        )]
        words: Vec<OsString>,
    },
    #[command(
        about = "show what agents ask for, and change the policy when you say yes",
        long_about = "Shows what agents ask for, and changes the policy when you say yes.
The agents are those of the camp that covers the folder you stand in.
A no removes the proposal. With a number, it says yes to that proposal without asking.
Without a terminal to ask in, it prints the proposals and changes nothing.",
        after_help = "Examples:
  tenter approve
  tenter approve 7"
    )]
    Approve {
        #[arg(value_name = "number", value_hint = ValueHint::Other, help = "the proposal to say yes to")]
        number: Option<OsString>,
    },
    #[command(
        about = "stop the camp and its tents",
        long_about = "Stops the camp and its tents.
The camp is the one that covers the folder you stand in.
tenter down asks before it stops running tents.
It takes back every yes you gave in tenter up, so the next one asks again.
After a reboot there is no camp, and it then takes back the yes kept for the project around the folder you stand in.",
        after_help = "Examples:
  tenter down
  tenter down --yes"
    )]
    Down {
        #[arg(long, help = "stop running tents without asking")]
        yes: bool,
    },
    #[command(
        about = "print a script that completes tenter's commands in a shell",
        long_about = "Prints a script that completes tenter's commands in a shell.
The help of each shell says how to use its script.",
        arg_required_else_help = false,
        subcommand_value_name = "command"
    )]
    Completion {
        #[command(subcommand)]
        script: Script,
    },
    #[command(
        about = "print the help of tenter or of one command, or with index a list of every command",
        long_about = "Prints the help of the command, or that of tenter as a whole without one.
With index in place of a command, it lists every command of tenter with its arguments and options, in markdown.",
        after_help = "Examples:
  tenter help
  tenter help run
  tenter help index"
    )]
    Help {
        #[arg(value_name = "command", value_hint = ValueHint::Other, help = "the names that lead to the command")]
        names: Vec<OsString>,
    },
}

/// The packs that a tent is started without.
#[derive(Debug, Args)]
pub struct LeftOut {
    #[arg(
        long = "without",
        value_name = "pack",
        value_hint = ValueHint::Other,
        value_parser = filled("name a pack, as in --without claude"),
        allow_hyphen_values = true,
        help = "leave this pack of the policy out of the tent; can be given several times"
    )]
    pub packs: Vec<OsString>,
}

/// A completion script, by the shell it is for.
#[derive(Debug, Subcommand)]
pub enum Script {
    #[command(
        about = "print the completion script for bash",
        long_about = "Prints the completion script for bash.
To have it in every new shell, put this line in ~/.bashrc:

  source <(tenter completion bash)

Bash shows no descriptions, with or without the option for them.",
        after_help = "Examples:
  tenter completion bash"
    )]
    Bash(ScriptOptions),
    #[command(
        about = "print the completion script for zsh",
        long_about = "Prints the completion script for zsh.
To have it in every new shell, put these lines in ~/.zshrc. The first is there already when completion works:

  autoload -U compinit; compinit
  source <(tenter completion zsh)",
        after_help = "Examples:
  tenter completion zsh"
    )]
    Zsh(ScriptOptions),
    #[command(
        about = "print the completion script for fish",
        long_about = "Prints the completion script for fish.
To have it in every new shell, write it to a file once:

  tenter completion fish > ~/.config/fish/completions/tenter.fish",
        after_help = "Examples:
  tenter completion fish"
    )]
    Fish(ScriptOptions),
}

/// How a completion script is written.
#[derive(Debug, Args)]
pub struct ScriptOptions {
    #[arg(long, help = "leave out what each command and option is for")]
    pub no_descriptions: bool,
}

/// Returns what reads the value of an argument, and refuses an empty one.
/// The refusal ends with the advice, which says what to write instead.
fn filled(advice: &'static str) -> impl TypedValueParser<Value = OsString> {
    OsStringValueParser::new().try_map(move |value| {
        if value.is_empty() {
            return Err(format!("it is empty: {advice}"));
        }
        Ok(value)
    })
}
