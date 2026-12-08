// Package grants loads the caller's grants file, the one source of what a restriction allows.
// The file lists the path grants, the environment variables the program keeps and the network it reaches.
// Under network.access proxy the network section sets up the proxy that serves the program's network.
// It also sets the upload budgets the proxy holds untrusted hosts to, under log or enforce.
// The package resolves the path grants on the machine and builds the Landlock rules they yield.
// It refuses a grant that lets the program write a file tenter trusts, such as the grants file or the events file.
// It also refuses one that reaches a file the program must not open at all, such as the daily budget's lock file.
// It builds the program's environment and names the TCP layer the network section asks for.
package grants
