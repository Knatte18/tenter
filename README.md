# tenter

tenter confines a process tree on Linux with Landlock.
It applies a ruleset built from a configured list of grants, then starts the program it was given,
so the program and every process it starts stay inside what the grants allow.

The grant list is configuration, never code:
tenter ships a default list, and a caller extends it with grants of its own.

Status: under development, not yet usable.
