//! Writes the completion script of each shell from the table of commands.
//!
//! A script offers commands, options, folders and files. It is always the same, and starts no program.

use super::commands::{Choice, Command, Does, KEYS_TO_ASK_FOR, Shell, TENTER, Takes, Value};

/// The start of the script for bash, up to what is known about each command.
/// `command` is the first word that is no option, and `first` is the first such word after that.
const BASH_START: &str = r#"# Completes the commands of tenter in bash.
_tenter() {
    local word=${COMP_WORDS[COMP_CWORD]} before=${COMP_WORDS[COMP_CWORD-1]}
    local command='' first='' words='' options='' kind='' at
    [[ $word == = ]] && word=''
    COMPREPLY=()
    for ((at = 1; at < COMP_CWORD; at++)); do
        [[ ${COMP_WORDS[at]} == -* ]] && continue
        command=${COMP_WORDS[at]}
        break
    done
    for ((at++; at < COMP_CWORD; at++)); do
        case $command${COMP_WORDS[at]} in
"#;

/// What follows the options that take a value, up to what is known about each command.
const BASH_MIDDLE: &str = r#"            "$command"-*) ;;
            *) first=${COMP_WORDS[at]}; break ;;
        esac
    done
    case $command in
"#;

/// The end of the script for bash.
const BASH_END: &str = r#"    esac
    if [[ $word == -* ]]; then
        COMPREPLY=($(compgen -W "$options" -- "$word"))
    elif [[ -n $words ]]; then
        COMPREPLY=($(compgen -W "$words" -- "$word"))
    elif [[ -n $kind ]]; then
        compopt -o filenames 2> /dev/null
        mapfile -t COMPREPLY < <(compgen -A "$kind" -- "$word")
    fi
}
complete -F _tenter tenter
"#;

/// The start of the script for zsh, up to the options of tenter itself.
const ZSH_START: &str = r#"#compdef tenter
compdef _tenter tenter

_tenter() {
    local curcontext="$curcontext" state line
    local -a commands
    typeset -A opt_args
    _arguments -C '(- *)'{-h,--help}"#;

/// What follows the options of tenter itself in the script for zsh, up to the names of the commands.
const ZSH_MIDDLE: &str = r#" '1: :->command' '*:: :->rest'
    case $state in
        command)
            commands=(
"#;

/// The end of the script for zsh, which also completes at once when the shell loads it as a function.
const ZSH_END: &str = r#"            esac
            ;;
    esac
}

if [ "$funcstack[1]" = "_tenter" ]; then
    _tenter
fi
"#;

/// The start of the script for fish, with the function that tells which command is being written.
const FISH_START: &str = r#"# Completes the commands of tenter in fish.
function __tenter_is --description 'Tell whether the first word that is no option is the one given'
    set -l words (commandline -opc)
    set -e words[1]
    for word in $words
        string match -q -- '-*' $word; and continue
        test "$word" = "$argv[1]"
        return
    end
    test -z "$argv[1]"
end
function __tenter_has_program --description 'Tell whether the program of the command given first is written'
    set -l words (commandline -opc)
    set -e words[1]
    set -l command ''
    set -l is_value 0
    for word in $words
        if test $is_value = 1
            set is_value 0
        else if contains -- $word $argv[2..]
            set is_value 1
        else if string match -q -- '-*' $word
            continue
        else if test -z "$command"
            test "$word" = "$argv[1]"; or return 1
            set command $word
        else
            return 0
        end
    end
    return 1
end
complete -c tenter -f
"#;

/// Returns the script for the shell. Without descriptions it does not say what each command and option is for.
pub fn script(shell: Shell, is_described: bool) -> String {
    match shell {
        Shell::Bash => bash(),
        Shell::Zsh => zsh(is_described),
        Shell::Fish => fish(is_described),
    }
}

/// Returns the names of the commands right below the one given, with spaces between them.
fn names_below(command: &Command) -> String {
    let names: Vec<&str> = command.below.iter().map(|one| one.name).collect();
    names.join(" ")
}

/// Returns the options that can come after the name of the command, those of the commands below it included.
fn options_after(command: &Command) -> Vec<&'static Choice> {
    let mut options: Vec<&'static Choice> = Vec::new();
    let below = command.below.iter().flat_map(|one| one.options);
    for option in command.options.iter().chain(below) {
        if !options.iter().any(|known| known.name == option.name) {
            options.push(option);
        }
    }
    options
}

/// Returns the options as a user writes them, and those for the help after them, with spaces between them.
fn option_words(options: impl IntoIterator<Item = &'static Choice>) -> String {
    let options = options.into_iter();
    let words: String = options
        .map(|option| format!("--{} ", option.name))
        .collect();
    words + "-h --help"
}

/// Returns the text as one word of a shell. It must hold no backslash.
fn quoted(text: &str) -> String {
    format!("'{}'", text.replace('\'', r"'\''"))
}

/// Returns the script for bash, which has no place for descriptions.
fn bash() -> String {
    let mut script = String::from(BASH_START);
    for command in TENTER.below {
        for option in command
            .options
            .iter()
            .filter(|option| option.value.is_some())
        {
            let (name, option) = (command.name, option.name);
            // Bash makes a word of its own of the sign between an option and its value.
            script.push_str(&format!(
                "            {name}--{option}) ((at++)); [[ ${{COMP_WORDS[at]}} == = ]] && ((at++)) ;;\n"
            ));
        }
    }
    script.push_str(BASH_MIDDLE);
    let all = names_below(&TENTER);
    let options = option_words(TENTER.options);
    script.push_str(&format!(
        "        '') words='{all}' options='{options}' ;;\n"
    ));
    for command in TENTER.below {
        let options = option_words(options_after(command));
        let name = command.name;
        script.push_str(&format!(
            "        {name})\n            options='{options}'\n"
        ));
        for line in bash_arguments(command) {
            script.push_str(&format!("            {line}\n"));
        }
        script.push_str("            ;;\n");
    }
    script.push_str(BASH_END);
    script
}

/// Returns the lines of the script for bash that say what the command takes beside its options.
fn bash_arguments(command: &Command) -> Vec<String> {
    let mut lines = Vec::new();
    match command.takes {
        _ if command.does == Does::Group => {
            lines.push(format!(
                "[[ -z $first ]] && words='{}'",
                names_below(command)
            ));
        }
        Takes::Nothing | Takes::Number => {}
        // Which commands there are stands in the policy, and what follows one belongs to it.
        Takes::Listed => lines.push("[[ -n $first ]] && kind=file options=''".into()),
        Takes::Proposal => lines.push(format!(
            "[[ -z $first ]] && words='{KEYS_TO_ASK_FOR}' || options=''"
        )),
        Takes::Folder => lines.push("[[ -z $first ]] && kind=directory".into()),
        Takes::Path => lines.push("[[ -z $first ]] && kind=file".into()),
        // Everything after the program belongs to the program.
        Takes::Program => lines.push("kind=file; [[ -n $first ]] && options=''".into()),
        Takes::Command => {
            lines.push(format!(
                "[[ -z $first ]] && words='{}'",
                names_below(&TENTER)
            ));
            for group in TENTER.below.iter().filter(|one| one.does == Does::Group) {
                let (name, names) = (group.name, names_below(group));
                lines.push(format!("[[ $first == {name} ]] && words='{names}'"));
            }
        }
    }
    for option in command.options {
        let kind = match option.value {
            None => continue,
            Some(Value::Folder) => "directory",
            // Which packs there are stands in the policy, which no script reads.
            Some(Value::Pack | Value::Label) => "''",
        };
        let name = option.name;
        lines.push(format!(
            "[[ -z $first && ($before == --{name} || $before == = && ${{COMP_WORDS[COMP_CWORD-2]}} == --{name}) ]] \
             && kind={kind}"
        ));
    }
    lines
}

/// Returns the script for zsh.
fn zsh(is_described: bool) -> String {
    let mut script = String::from(ZSH_START);
    let described = |option: &Choice| {
        if is_described {
            format!("--{}[{}]", option.name, option.line)
        } else {
            format!("--{}", option.name)
        }
    };
    for option in TENTER.options {
        // Nothing goes together with an option of tenter itself.
        let spec = quoted(&format!("(- *){}", described(option)));
        script.push_str(&format!(" {spec}"));
    }
    script.push_str(ZSH_MIDDLE);
    for command in TENTER.below {
        let shown = if is_described {
            quoted(&format!("{}:{}", command.name, command.line))
        } else {
            quoted(command.name)
        };
        script.push_str(&format!("                {shown}\n"));
    }
    script.push_str(
        "            )\n            _describe -t commands command commands\n            ;;\n        \
         rest)\n            case $words[1] in\n",
    );
    for command in TENTER.below {
        let mut specs = vec!["'(- *)'{-h,--help}".to_owned()];
        for option in options_after(command) {
            let option_spec = described(option);
            specs.push(match option.value {
                Some(Value::Folder) => quoted(&format!("*{option_spec}:folder:_files -/")),
                Some(Value::Pack) => quoted(&format!("*{option_spec}:pack:")),
                Some(Value::Label) => quoted(&format!("{option_spec}:text:")),
                None => quoted(&option_spec),
            });
        }
        specs.extend(zsh_arguments(command));
        let (name, specs) = (command.name, specs.join(" "));
        // The options of tenter end where a program to run begins.
        let end = match command.takes {
            Takes::Program | Takes::Listed => "-A '-*' ",
            _ => "",
        };
        script.push_str(&format!(
            "                {name}) _arguments {end}{specs} ;;\n"
        ));
    }
    script.push_str(ZSH_END);
    script
}

/// Returns what tells zsh which arguments the command takes beside its options.
fn zsh_arguments(command: &Command) -> Vec<String> {
    match command.takes {
        _ if command.does == Does::Group => {
            vec![quoted(&format!("1:command:({})", names_below(command)))]
        }
        Takes::Nothing => Vec::new(),
        Takes::Number => vec![quoted("1:number:")],
        Takes::Listed => vec![quoted("1:name:"), quoted("*:argument:_files")],
        Takes::Proposal => vec![
            quoted(&format!("1:key:({KEYS_TO_ASK_FOR})")),
            quoted("2:value:_files"),
            quoted("3:reason:"),
        ],
        Takes::Folder => vec![quoted("1:folder:_files -/")],
        Takes::Path => vec![quoted("1:path:_files")],
        Takes::Program => vec![quoted("1:program:_files"), quoted("*:argument:_files")],
        Takes::Command => {
            let groups = TENTER.below.iter().filter(|one| one.does == Does::Group);
            let below: Vec<String> = groups.map(names_below).collect();
            vec![
                quoted(&format!("1:command:({})", names_below(&TENTER))),
                quoted(&format!("2::command:({})", below.join(" "))),
            ]
        }
    }
}

/// Returns the condition of fish that holds once the program that the command takes is written.
fn fish_has_program(command: &Command) -> String {
    let mut condition = format!("__tenter_has_program {}", command.name);
    for option in command
        .options
        .iter()
        .filter(|option| option.value.is_some())
    {
        condition.push_str(&format!(" --{}", option.name));
    }
    condition
}

/// Returns the script for fish.
fn fish(is_described: bool) -> String {
    let mut script = String::from(FISH_START);
    let programs = TENTER.below.iter();
    let programs = programs.filter(|command| matches!(command.takes, Takes::Program));
    let before_program: Vec<String> = programs
        .map(|command| format!("not {}", fish_has_program(command)))
        .collect();
    let before_program = before_program.join("; and ");
    script.push_str(&format!(
        "complete -c tenter -n '{before_program}' -s h -l help\n"
    ));
    let mut add = |when: &str, what: &str, line: &str| {
        let line = if is_described && !line.is_empty() {
            // Fish takes a quote with a backslash in a text in quotes, and not the way of the other shells.
            format!(" -d '{}'", line.replace('\'', r"\'"))
        } else {
            String::new()
        };
        script.push_str(&format!(
            "complete -c tenter -n '__tenter_is {when}' {what}{line}\n"
        ));
    };
    const FOLDERS: &str = "-a '(__fish_complete_directories)'";
    for option in TENTER.options {
        add("\"\"", &format!("-l {}", option.name), option.line);
    }
    for command in TENTER.below {
        add("\"\"", &format!("-a {}", command.name), command.line);
    }
    for command in TENTER.below {
        let name = command.name;
        // The options of tenter end where a program to run begins.
        let takes_options = match command.takes {
            Takes::Program => format!("{name}; and not {}", fish_has_program(command)),
            _ => name.to_owned(),
        };
        for option in options_after(command) {
            let what = match option.value {
                Some(Value::Folder) => format!("-l {} -x {FOLDERS}", option.name),
                Some(Value::Pack | Value::Label) => format!("-l {} -x", option.name),
                None => format!("-l {}", option.name),
            };
            add(&takes_options, &what, option.line);
        }
        for one in command.below {
            add(name, &format!("-a {}", one.name), one.line);
        }
        match command.takes {
            Takes::Nothing | Takes::Number | Takes::Listed => {}
            Takes::Proposal => add(name, &format!("-a \"{KEYS_TO_ASK_FOR}\""), ""),
            Takes::Folder => add(name, FOLDERS, ""),
            Takes::Path | Takes::Program => add(name, "-F", ""),
            Takes::Command => {
                let below = TENTER.below.iter().flat_map(|one| one.below);
                for one in TENTER.below.iter().chain(below) {
                    add(name, &format!("-a {}", one.name), one.line);
                }
            }
        }
    }
    script
}
