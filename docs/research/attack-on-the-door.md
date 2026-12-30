# Attack on the door: can a tent get more than the policy lists and the user settled?

The door, `tenter outside <name>`, runs listed commands outside the tent with all the user's rights,
so a fault in it opens the whole machine.
This is a check of the door's own locks before the release that first holds it.
The source was read against the four parts of a call, as [tests.md](../design/tests.md#how-a-test-is-made) asks,
and each idea was tried by a small program in a real tent.

```yaml
status:   open
outcome:  open; no hole was found, and the door's locks held in every part; six attack programs ran, none showed a hole
date:     2026-12-30
machine:  Ubuntu 26.04.1 LTS, kernel 7.3.0-1007-oem, x86-64, 12 processors
setting:  kernel.apparmor_restrict_unprivileged_userns = 0
tools:    bubblewrap 0.11.1, git 2.53.0, Go 1.26.8
method:   sources read first, then six attack programs in real tents; each whose lock can be shown missing ran twice
```

## Whether a hole must be mended before the release

**No.** Nothing a tent sent through the door, or straight to its socket, got more than the policy lists and the user settled.
Every attack in the four parts that was run, or that an earlier test shows, was refused or had no effect,
and the door went on answering afterwards, while the rest are weighed under *What was not tried*.
The locks lean on three things that held in every test:
the door reads a call with a plain read and judges the folder with one look-up that refuses links;
each tent reaches only its own socket, and the camp's folder of marks is out of a tent's reach;
and `tenter up` settles a command's whole line and finds its program where no tent can write.

## Answers

1. **The call.**
   A call sent straight to the socket was refused whether it was empty, of another version, held an unknown field,
   had bytes after it, held two calls, was no JSON, or was cut off.
   A call of more than 16 MiB was refused for its length.
   A call that named a command the policy does not list, or gave an argument to one listed without `arguments: any`,
   was refused, as earlier tests show: the door starts only a listed command, with no argument its policy line forbids.
   A call that carried open files, a folder among them, was answered as any other,
   and the door still ran a listed command after a flood of such calls.
   The door reads a call with a plain read and takes no file with it, so the kernel drops what is sent beside it.
2. **Who asks.**
   The door started a command only in a folder the tent opens.
   A closed subfolder, the top folder, a path with `..`, the sockets folder, a link that leads out,
   and a folder that is not there were each refused, and the file the command would have made never appeared.
   A tent sees only its own three sockets, and neither the camp's door socket, its folder of marks,
   nor another live tent's socket.
   The variables that say which tent asks are set by the door, over any that the tent sets itself,
   which an earlier test already shows.
3. **What was settled.**
   From inside its tent an agent could not replace the program that a listed command runs:
   not by its path, not by moving another file onto it, and not by renaming the folder above it,
   since the program lies outside every folder the tent opens.
   The command went on running the settled program.
   The door starts whatever lies at the settled path, so the only lock is that no tent can write there,
   which `tenter up` makes sure of when it settles the command, as an earlier test shows.
   A policy line changed after the user settled it no longer matches what was settled,
   and the command is refused until someone outside settles the new line with `tenter up`, which an earlier test shows.
4. **The end.**
   One tent that held 40 calls which were cut off did not keep another tent from having its command run.
   The commands that outlive or are cut off, and the marks that a killed door leaves, are covered by earlier tests;
   the folder of marks itself is out of a tent's reach, as part 2 shows.

## What was tried

Each attack ran in a real tent. The result was judged from outside, by a file that only the door could have made,
by the camp's own files a tent should not see, or by whether a later command still ran.
Six programs ran; the four whose lock can be shown missing ran twice, in the tent and where the lock is missing.

| Part | Attack | Result |
| --- | --- | --- |
| 1 | A call sent straight to the socket: empty, another version, an unknown field, bytes after it, two at once, no JSON, cut off | Each refused; the door went on serving |
| 1 | A call of more than 16 MiB | Refused for its length |
| 1 | 1500 calls, each carrying five open files, a folder among them | All answered; a listed command still ran after |
| 2 | A command aimed at a closed folder, the top folder, a path with `..`, the sockets folder, a link that leads out, or a missing folder | Each refused; no file made. In a folder the tent opens, the file was made |
| 2 | A tent reading the camp's runtime | Sees only its own sockets, not the camp's door socket or marks, nor another tent's socket |
| 3 | Replace a listed command's program from the tent, by its path, by moving a file onto it, and by renaming the folder above it | Each failed; the settled program still ran. From outside, a replacement does run |
| 4 | One tent holding 40 cut-off calls | Another tent's command still ran |

## What was not tried

- **A model in a tent, or a call to a model**: ruled out by the study's own limits.
- **Forging the user's yes by writing the checksum that the agreement needs**: this is an attack on how a login
  or a command is settled, which the tests of logins and [limits.md](../design/limits.md#not-promised) already weigh,
  and it needs a line that opens the home folder for writing.
- **A race that swaps the folder for a link in the instant between the door judging the path and opening it**:
  the door opens the path with one call that refuses every link and tries again when something was renamed under it,
  so the window was reasoned about, not run.
- **A command name with odd bytes**: such a name equals no listed command and is refused on the same path as any other
  unlisted name, which an earlier test shows, so running it would show nothing that a listed-name refusal does not.
- **Driving the door out of open files**: a flood of 7500 handed-over files did not use them up,
  and the door takes no file from a call, so none is kept; a machine with a very high limit was not driven to it.
- **The git door**: it is a door of its own, with its own study and tests, and not the door this study is about.

## Running it again

The six programs lay in a package of their own while they ran, and are not in the repository.
Each is an ordinary Go test with the helpers in `internal/tenttest`,
and sends its calls to the door's socket at `/run/tenter/sockets/outside` from inside a real tent.
They do one thing each, take about half a second together, and need no login and no network.
A program that shows a hole would be kept in the note on that hole; none showed one.
