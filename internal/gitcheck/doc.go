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
// Its config and config.worktree are parsed whether or not the start can write them, in git's config syntax alone.
// Each file include.path or includeIf.<condition>.path names is a redirect path too, whatever the condition.
// Each such file is parsed in turn.
// A path of 4096 bytes or more in such a key names nothing.
// Each directory core.hooksPath names is a redirect path, with each entry in it.
// A relative core.hooksPath resolves against each work tree or bare layout naming the git directory.
// It also resolves against each git directory those places name, and each directory core.worktree names.
// A config file that cannot be parsed or is larger than 16 MiB fails the snapshot.
// So does an include chain that loops or is more than 10 includes deep.
// So do one git directory's includes that name more than 10000 files, repeats counted, or hold more than 64 MiB.
// At the check such includes are a finding, and the paths found up to the bound are still judged.
// The walk cannot read a directory it cannot list, or one in which it cannot lstat a listed name.
// Such a directory below a tree's root is recorded by its device, inode, mode and change time, and not walked.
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
// It lists the hook directories and parses the config files again, and a path they now name counts as appeared.
// A new or retargeted symbolic link there is itself renamed, and nothing below it judged.
// So is a directory it cannot read, unless the snapshot recorded it unchanged, and a hook directory it cannot list.
// The rename is the caller's, so the package itself renames nothing.
// It reads nothing through git, and runs no git.
package gitcheck
