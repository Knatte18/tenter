// Package contract states a Landlock ruleset and a network policy as a plain contract for a reader who knows no Landlock:
// the paths a restricted process may read, execute, write or only list, and what it reaches beyond them.
// It also states the paths whose devices the process may make ioctl calls on.
package contract
