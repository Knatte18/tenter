// Package grants loads the caller's grants file, the one source of what a restriction allows.
// The file lists the path grants and the paths that stay read-only inside a start.
// It lists the environment variables the program keeps and the network it reaches.
// Under network.access proxy the network section sets up the proxy that serves the program's network.
// It also sets the upload budgets the proxy holds untrusted hosts to, under log or enforce.
// It sets the trusted routes and the optional unix listener through which the program reaches the caller's trusted hosts.
// A route may pin the program's own Authorization to the tokens of files the caller names.
// The package resolves the path grants on the machine and builds the Landlock rules they yield.
// It resolves the read-only paths into the read-only mounts of a start and the pins on the directories above them.
// It lists the files tenter trusts and refuses a grant that lets the program write or remove one.
// A read-only mount of the start over such a file lifts that refusal.
// It also refuses one that lets the program open a lock file or a credential file at all.
// It reads a trusted route's credential and builds the program's environment.
// It names the TCP layer the network section asks for.
package grants
