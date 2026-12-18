// Package grants loads the caller's grants file, the one source of what a restriction allows.
// The file lists the path grants and the paths that stay read-only inside a start.
// Its git_check section names the trees whose git places a start checks.
// It declares placeholders, which only such a path or a trusted route's credential or token file may open with.
// Each start fills a placeholder with a checked value.
// It lists the environment variables the program keeps, by exact name or by prefix, or is given,
// and the network it reaches.
// Its required key asks a start to refuse when a layer of the confinement is missing.
// Under network.access proxy the network section sets up the proxy that serves the program's network.
// It also sets the upload budgets the proxy holds untrusted hosts to under log or enforce.
// Its optional host list names the untrusted hosts a tunnel may reach.
// It sets the trusted routes and the optional unix listener through which the program reaches the caller's trusted hosts.
// A route may pin the program's own Authorization to the tokens of files the caller names.
// The package resolves the path grants on the machine and builds the Landlock rules they yield.
// A grant on a directory may leave out named children.
// It then resolves into a grant on each other child present at the start, and listing alone on the directory.
// The excepted files and the children are read through one handle on the directory.
// It refuses a grant whose path passes through a link the program can remove under a write or socket grant of the list.
// It resolves the read-only paths into the read-only mounts of a start and the pins on the directories above them.
// It also resolves those under missing: forbid that do not exist into the elements a start keeps from appearing.
// On Linux it reads the type a type: file entry asks for following no link.
// It keeps each path such an entry skips as no regular file, for a start to read again before its program runs.
// Its private section turns on a private /tmp and a private home, each an empty tmpfs with its own access.
// A place may set a size in bytes, which the package parses when the file loads.
// The package resolves each place, and refuses a grant on a place's own path and an except grant at or beneath one.
// It plans what a start binds, makes and links in each place from the grants and read-only paths beneath it.
// A forbidden path in a place's tmpfs beneath no bind is dropped, since a name made there never reaches the host.
// It resolves the git_check entries into the directories a start checks.
// It also tells whether a start can write a path: under a write grant and under none of its read-only mounts.
// It lists the files tenter trusts and refuses a grant that lets the program write or remove one.
// A read-only mount of the start over such a file lifts that refusal.
// It also refuses one that lets the program open a lock file or a credential file at all.
// It refuses a write or socket grant that covers the approval store or lies inside it,
// and every other grant that reaches the store's change log, lock file, staging directories or a link on its path.
// It refuses one that covers a config directory approved as standing or lies inside one.
// A read-only mount of the start over that directory lifts this refusal.
// For a git_check start it refuses a grant on tenter's own cgroup.
// It also refuses a write grant at, above or below a cgroup v2 mount.
// It refuses a grant with any access at, above or below the registration directory of the freeze verb's starts.
// It decides whether a grant reaches the pseudo-terminals under /dev/pts.
// It refuses such a grant for a start without namespaces, and a grant on one entry under /dev/pts in every start.
// It reads a trusted route's credential and builds the program's environment.
// It names the TCP layer the network section asks for.
package grants
