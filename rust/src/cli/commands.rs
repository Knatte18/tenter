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
    /// Whether a folder follows the option, which can then be given several times. Any other is a switch.
    pub takes_folder: bool,
    pub line: &'static str,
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
    Down,
    Help,
    Script(Shell),
    /// Nothing, since one of the commands below it must be named.
    Group,
}

/// A shell that tenter has a script for.
#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Shell {
    Bash,
    Zsh,
    Fish,
}

/// The option that keeps what is said about each command out of a script.
const NO_DESCRIPTIONS: &[Choice] = &[Choice {
    name: "no-descriptions",
    takes_folder: false,
    line: "leave out what each command and option is for",
}];

/// The command `tenter` itself, with every other command below it.
pub const TENTER: Command = Command {
    name: "tenter",
    line: "run a program in a tent, where it sees only what a policy opens",
    about: "tenter runs a program on Linux in a tent, where it sees only what a policy opens.",
    examples: &[],
    takes: Takes::Nothing,
    options: &[Choice {
        name: "version",
        takes_folder: false,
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
A folder that already has a _tenter is left as it is.",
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
It also copies the shipped packs in use to _tenter/packs, and replaces an older copy that nobody has changed.
tenter up asks before it lets the tents use a login that is new or changed.",
        examples: &["tenter up", "tenter up ./shop"],
        takes: Takes::Folder,
        options: &[Choice {
            name: "yes",
            takes_folder: false,
            line: "agree to the logins it shows, without asking",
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
        ],
        takes: Takes::Program,
        options: &[Choice {
            name: "write",
            takes_folder: true,
            line: "let the program change only this folder of the project; can be given several times",
        }],
        below: &[],
        does: Does::Run,
    },
    Command {
        name: "show",
        line: "show all that a tent started here would open, or whether one path is open and why",
        about: "Shows all that a tent started here would open, or whether one path is open and why.
It makes no tent and changes nothing.",
        examples: &["tenter show", "tenter show .env"],
        takes: Takes::Path,
        options: &[],
        below: &[],
        does: Does::Show,
    },
    Command {
        name: "list",
        line: "list the running tents of this camp",
        about: "Lists the running tents of this camp.
The camp is the one that covers the folder you stand in.
Each line has the program, its folder, when it started, and the process number of its tenter run.",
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
            takes_folder: false,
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
            takes_folder: false,
            line: "show only the refused addresses, each once",
        }],
        below: &[],
        does: Does::Log,
    },
    Command {
        name: "down",
        line: "stop the camp and its tents",
        about: "Stops the camp and its tents.
The camp is the one that covers the folder you stand in.
tenter down asks before it stops running tents.",
        examples: &["tenter down", "tenter down --yes"],
        takes: Takes::Nothing,
        options: &[Choice {
            name: "yes",
            takes_folder: false,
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
