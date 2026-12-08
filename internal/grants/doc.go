// Package grants loads the caller's grants file, the one source of what a restriction allows.
// It resolves the file's path grants on the machine and builds the Landlock rules they yield.
package grants
