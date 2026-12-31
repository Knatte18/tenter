//! The one table of the commands of `tenter`, with their options and what is said about each.

/// A command, or a group of commands.
pub struct Command {
    pub name: &'static str,
    /// What the command is for, in one line that begins with a small letter and has no period at the end.
    pub line: &'static str,
    /// What its help says first.
    pub about: &'static str,
    pub examples: &'static [&'static str],
    pub takes: Takes,
    /// The options beside `--help`, which every command has.
    pub options: &'static [Choice],
    /// The commands of a group, which come right after its name. Only a group has any.
    pub below: &'static [Command],
    pub does: Does,
}

/// An option of a command.
pub struct Choice {
    /// The name without the two dashes.
    pub name: &'static str,
    /// What follows the option. An option without a value is a switch.
    pub value: Option<Value>,
    pub line: &'static str,
}

/// What the value of an option names.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Value {
    Folder,
    /// A pack that the policy names.
    Pack,
    /// A text of the user's own, of which one counts.
    Label,
}

impl Value {
    /// Returns the word that stands for the value in a help.
    pub fn word(self) -> &'static str {
        match self {
            Self::Folder => "folder",
            Self::Pack => "pack",
            Self::Label => "text",
        }
    }

    /// Returns a value that a user could write.
    pub fn example(self) -> &'static str {
        match self {
            Self::Folder => "./docs",
            Self::Pack => "claude",
            Self::Label => "review",
        }
    }
}

/// What a command takes beside its options.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Takes {
    Nothing,
    /// At most one folder.
    Folder,
    /// At most one path.
    Path,
    /// A program, and everything after it.
    Program,
    /// The key of a line for the policy, its value, and why it is needed.
    Proposal,
    /// The name of a command that the policy lists under `outside`, and everything after it.
    Listed,
    /// At most one number of a proposal.
    Number,
    /// The names that lead to a command.
    Command,
}

/// What is done for a command.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Does {
    Init,
    Up,
    Run,
    Show,
    List,
    Camps,
    Log,
    Ask,
    Outside,
    Approve,
    Down,
    Help,
    Script(Shell),
    /// Nothing, since one of the commands below it must be named.
    Group,
}

impl Does {
    /// Reports whether it is done in a tent, for the agent there, and nowhere else.
    pub fn is_for_tents(self) -> bool {
        matches!(self, Self::Ask | Self::Outside)
    }
}

/// A shell that tenter has a script for.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Shell {
    Bash,
    Zsh,
    Fish,
}

/// The keys of the policy that an agent can ask for a line under, with a space between them.
pub const KEYS_TO_ASK_FOR: &str = "network commands read write";

/// The option that keeps what is said about each command out of a script.
const NO_DESCRIPTIONS: &[Choice] = &[Choice {
    name: "no-descriptions",
    value: None,
    line: "leave out what each command and option is for",
}];

/// The option that leaves a pack out of one tent.
const WITHOUT: Choice = Choice {
    name: "without",
    value: Some(Value::Pack),
    line: "leave this pack of the policy out of the tent; can be given several times",
};

/// The command `tenter` itself, with every other command below it.
pub const TENTER: Command = Command {
    name: "tenter",
    line: "run a program in a tent, where it sees only what a policy opens",
    about: "tenter runs a program on Linux in a tent, where it sees only what a policy opens.",
    examples: &[],
    takes: Takes::Nothing,
    options: &[Choice {
        name: "version",
        value: None,
        line: "print the version of tenter",
    }],
    below: COMMANDS,
    does: Does::Group,
};

/// The commands, in the order that the help lists them in.
const COMMANDS: &[Command] = &[
    Command {
        name: "init",
        line: "make a first policy in the folder",
        about: "Makes a first policy in the folder.
The policy is the file _tenter/policy.yaml, which says what the tents of the project open.
Without a folder, it is made in the one you stand in.
A folder that already has a _tenter is left as it is.
This page explains every key of a policy, such as commands for programs and network for addresses:
https://github.com/Knatte18/tenter/blob/main/docs/design/packs.md",
        examples: &["tenter init", "tenter init ./shop"],
        takes: Takes::Folder,
        options: &[],
        below: &[],
        does: Does::Init,
    },
    Command {
        name: "up",
        line: "start the camp of the project in the folder",
        about: "Starts the camp of the project in the folder.
The folder is a _tenter folder, or one that holds a _tenter folder.
Without a folder, it is the one that the variable TENTER_CONFIG_DIR names, or else the one you stand in.
A camp that is already started gets a new camp daemon, and its tents live on.
When nothing has changed and only its door process has ended, it keeps the daemon and gets a new door process.
It also copies the shipped packs in use to _tenter/packs, and replaces an older copy that nobody has changed.
tenter up asks before it lets the tents use a login, or have a command run outside, that is new or changed.
A yes lasts until tenter down.
The exit code is 3 when it must ask and there is no terminal to ask in, and 125 when it fails for another reason.",
        examples: &["tenter up", "tenter up ./shop"],
        takes: Takes::Folder,
        options: &[Choice {
            name: "yes",
            value: None,
            line: "agree to the logins and commands it shows, without asking",
        }],
        below: &[],
        does: Does::Up,
    },
    Command {
        name: "run",
        line: "run the program in a new tent",
        about: "Runs the program in a new tent.
The program starts in the folder you stand in, which the camp must cover.
tenter run first copies a shipped pack in use that is missing in _tenter/packs.
Everything after the program's name goes to the program, also --help.
The exit code is the program's own, or 128 and the signal's number when a signal ended it.
It is 125 when tenter could not start the program.",
        examples: &[
            "tenter run bash",
            "tenter run --write ./docs claude --resume",
            "tenter run --without claude dotnet test",
        ],
        takes: Takes::Program,
        options: &[
            Choice {
                name: "write",
                value: Some(Value::Folder),
                line: "let the program change only this folder of the project; can be given several times",
            },
            WITHOUT,
            Choice {
                name: "label",
                value: Some(Value::Label),
                line: "tell the commands that run outside for this tent, in TENTER_LABEL, what it is for",
            },
        ],
        below: &[],
        does: Does::Run,
    },
    Command {
        name: "show",
        line: "show all that a tent started here would open, or whether one path is open and why",
        about: "Shows all that a tent started here would open, or whether one path is open and why.
It makes no tent and changes nothing.",
        examples: &[
            "tenter show",
            "tenter show .env",
            "tenter show --without claude",
        ],
        takes: Takes::Path,
        options: &[WITHOUT],
        below: &[],
        does: Does::Show,
    },
    Command {
        name: "list",
        line: "list the running tents of this camp",
        about: "Lists the running tents of this camp.
The camp is the one that covers the folder you stand in.
Each line has the program, its folder, when it started, the process number of its tenter run,
and the packs of the policy that the tent was started without.",
        examples: &["tenter list"],
        takes: Takes::Nothing,
        options: &[],
        below: &[],
        does: Does::List,
    },
    Command {
        name: "camps",
        line: "list all your camps",
        about: "Lists all your camps.
It lists the same camps from any folder.",
        examples: &["tenter camps", "tenter camps --json"],
        takes: Takes::Nothing,
        options: &[Choice {
            name: "json",
            value: None,
            line: "print the camps as JSON, for a program to read",
        }],
        below: &[],
        does: Does::Camps,
    },
    Command {
        name: "log",
        line: "show what the tents asked the network for",
        about: "Shows what the tents asked the network for.
The tents are those of the camp that covers the folder you stand in.",
        examples: &["tenter log", "tenter log --refused"],
        takes: Takes::Nothing,
        options: &[Choice {
            name: "refused",
            value: None,
            line: "show only the refused addresses, each once, with the line of the policy that would open it, if any",
        }],
        below: &[],
        does: Does::Log,
    },
    Command {
        name: "ask",
        line: "ask from inside a tent for one line more in the policy",
        about: "Asks from inside a tent for one line more in the policy.
An agent runs it in its tent. Nothing opens until someone outside says yes with tenter approve,
and the change holds from the next tent.
The key and the value are network and one address, commands and one program, or read or write and one full path.
The reason says why the line is needed. It is one argument, so put it in quotes.",
        examples: &[
            "tenter ask network nuget.org 'dotnet restore fetches packages from there'",
            "tenter ask read /usr/share/dict 'the tests look words up there'",
        ],
        takes: Takes::Proposal,
        options: &[],
        below: &[],
        does: Does::Ask,
    },
    Command {
        name: "outside",
        line: "run from inside a tent a command that the policy lists under outside",
        about: "Runs from inside a tent a command that the policy lists under outside.
An agent runs it in its tent, and the command runs outside, with all the rights of the user.
In the tent, /etc/tenter names the commands it has.
The name alone does the same there, as start-db for tenter outside start-db. Only git keeps its own meaning.
Everything after the name goes to the command, which must be listed as a doorman to take it.
Input, output and errors pass as they come, and the exit code is the command's own.
It is 125 when tenter did not run the command or cut it off.
A call takes all input, also when the command reads none: in a loop that reads a list, end it with < /dev/null.
The command starts in the folder you stand in, and is stopped when tenter outside is.",
        examples: &["tenter outside start-db", "tenter outside queue add nightly"],
        takes: Takes::Listed,
        options: &[],
        below: &[],
        does: Does::Outside,
    },
    Command {
        name: "approve",
        line: "show what agents ask for, and change the policy when you say yes",
        about: "Shows what agents ask for, and changes the policy when you say yes.
The agents are those of the camp that covers the folder you stand in.
A no removes the proposal. With a number, it says yes to that proposal without asking.
Without a terminal to ask in, it prints the proposals and changes nothing.",
        examples: &["tenter approve", "tenter approve 7"],
        takes: Takes::Number,
        options: &[],
        below: &[],
        does: Does::Approve,
    },
    Command {
        name: "down",
        line: "stop the camp and its tents",
        about: "Stops the camp and its tents.
The camp is the one that covers the folder you stand in.
tenter down asks before it stops running tents.
It takes back every yes to the camp's logins and commands, so the next tenter up asks about them again.
After a reboot there is no camp, and it then takes back the yes kept for the project around the folder you stand in.",
        examples: &["tenter down", "tenter down --yes"],
        takes: Takes::Nothing,
        options: &[Choice {
            name: "yes",
            value: None,
            line: "stop running tents without asking",
        }],
        below: &[],
        does: Does::Down,
    },
    Command {
        name: "completion",
        line: "print a script that completes tenter's commands in a shell",
        about: "Prints a script that completes tenter's commands in a shell.
The help of each shell says how to use its script.",
        examples: &[],
        takes: Takes::Nothing,
        options: &[],
        below: SHELLS,
        does: Does::Group,
    },
    Command {
        name: "help",
        line: "print the help of tenter or of one command",
        about: "Prints the help of the command, or that of tenter as a whole without one.",
        examples: &["tenter help", "tenter help run"],
        takes: Takes::Command,
        options: &[],
        below: &[],
        does: Does::Help,
    },
];

/// The commands that print a script, one for each shell.
const SHELLS: &[Command] = &[
    Command {
        name: "bash",
        line: "print the completion script for bash",
        about: "Prints the completion script for bash.
To have it in every new shell, put this line in ~/.bashrc:

  source <(tenter completion bash)

Bash shows no descriptions, with or without the option for them.",
        examples: &["tenter completion bash"],
        takes: Takes::Nothing,
        options: NO_DESCRIPTIONS,
        below: &[],
        does: Does::Script(Shell::Bash),
    },
    Command {
        name: "zsh",
        line: "print the completion script for zsh",
        about: "Prints the completion script for zsh.
To have it in every new shell, put these lines in ~/.zshrc. The first is there already when completion works:

  autoload -U compinit; compinit
  source <(tenter completion zsh)",
        examples: &["tenter completion zsh"],
        takes: Takes::Nothing,
        options: NO_DESCRIPTIONS,
        below: &[],
        does: Does::Script(Shell::Zsh),
    },
    Command {
        name: "fish",
        line: "print the completion script for fish",
        about: "Prints the completion script for fish.
To have it in every new shell, write it to a file once:

  tenter completion fish > ~/.config/fish/completions/tenter.fish",
        examples: &["tenter completion fish"],
        takes: Takes::Nothing,
        options: NO_DESCRIPTIONS,
        below: &[],
        does: Does::Script(Shell::Fish),
    },
];
