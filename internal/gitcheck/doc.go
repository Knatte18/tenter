// Package gitcheck checks the git places of the trees a grants file's git_check section names, around one start.
//
// Before the program starts, Snapshot walks each tree, following no symbolic link and not descending into a .git.
// It records the tree's git places: each .git entry of any type, and each directory git would take for a bare layout.
// Such a directory holds a HEAD and either both objects and refs or a commondir.
// Each place names git directories.
// A .git directory or a bare layout names itself, and a .git file its gitdir: line's directory.
// A .git link names what its target does: a gitfile's directory, or the target itself.
// Each git directory's commondir names its common directory, which may name another in turn.
// A git directory's redirect paths are its config, config.worktree, commondir, hooks and each entry in hooks.
// A linked hooks is followed to its entries.
// A place or redirect path is recorded only where the start can write it, by its identity.
// A regular file is identified by its content hash up to 16 MiB, and by its metadata above that.
// A directory is identified by its device and inode, a link by its target and what it resolves to.
// Any other type is identified by its type alone.
// The device and inode of each directory above a recorded place or a redirect path are recorded too.
// A link there is recorded by its target, and the way to that target is recorded in the same manner.
//
// Once the start has ended, Check walks the trees again and compares them with the record before it renames anything.
// It renames aside a place the start can write that is new or changed, by its .git entry or a bare layout's HEAD,
// and a redirect path of a recorded git directory that appeared or changed.
// A new or retargeted symbolic link there is itself renamed, and nothing below it judged.
// The rename is the caller's, so the package itself renames nothing.
// It reads nothing through git, and runs no git.
package gitcheck
