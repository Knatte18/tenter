// Package grants loads the caller's grants file, the one source of what a restriction allows.
// The file lists the path grants, the environment variables the program keeps and the network it reaches.
// The package resolves the path grants on the machine and builds the Landlock rules they yield.
// It builds the environment the program keeps and names the TCP layer the network section asks for.
package grants
