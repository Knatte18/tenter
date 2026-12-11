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
// A place's own git directory, the first it names, holds the index of the place's work tree.
// The snapshot reads that index, versions 2, 3 and 4 up to 256 MiB, and records its gitlink entries by path.
// An index holding the split-index extension link or the sparse-index extension sdir fails the snapshot.
// So does one of another version, a larger one and one it cannot parse, with a line naming the way forward.
// The walk cannot read a directory it cannot list, or one in which it cannot lstat a listed name.
// Such a directory below a tree's root is not walked.
// It refuses the snapshot where the start can write it or a write grant lies at or below it.
// So does a symbolic link in a walked directory whose target, resolved as far as it exists, the start can write:
// one outside every tree, under a .git or inside a directory renamed aside, since the watch cannot see there.
// A place or redirect path is recorded only where the start can write it, by its identity.
// A regular file is identified by its content hash up to 16 MiB, and by its metadata above that.
// A directory is identified by its device and inode, a link by its target and what it resolves to.
// Any other type is identified by its type alone.
// The device and inode of each directory above a recorded place or a redirect path are recorded too.
// A link there is recorded by its target, and the way to that target is recorded in the same manner.
//
// The snapshot arms a watch on each path the watch judges, through the AddWatch it is given.
// It arms each before it lists or reads what the watch covers.
// A walked directory is watched for names.
// So is a recorded git directory, its hooks and each core.hooksPath directory.
// A recorded .git file, config, config.worktree, commondir, redirect file and index is watched for writes.
// That holds only where it is a regular file.
// A redirect path outside the walked directories is watched through its directory, or its nearest existing ancestor.
// So is a git directory outside them.
// Each existing directory above is watched too, up to the first walked directory or the first the start cannot write.
// A directory the watch is refused for lack of read permission is one the walk cannot read.
// Any other refusal stops the snapshot, as does one for lack of read permission outside the walked directories.
// The record keeps each watch descriptor with every role it serves, since one inode has one descriptor.
// It encodes to bytes, so a process that did not take the snapshot can hold it.
//
// While the start runs, JudgeChange judges one event on those watches against the record, as Check judges the tree.
// In a walked directory it judges the place a name makes or changes, and answers a directory that appeared for walking.
// It judges a symbolic link that appeared there by where it leads, as the snapshot does.
// In a git directory it judges the names of its redirect set, and in a hook directory every name.
// In a place's own git directory it judges the index name, and a written index, as Check judges an index.
// A written recorded file is judged by identity, and a file renamed over a recorded one is watched for writes again.
// A directory above a recorded path turned into a symbolic link is renamed; one replaced by a directory is walked.
// A directory that vanished drops the roles of the watches at or below its path.
// WalkWatched walks one directory as the snapshot walks, arming each directory before it lists it.
// It watches the recorded git directories below it again and judges their redirect sets again.
// A directory on the way to a redirect path outside every tree is armed alone, and the walk moves down that path.
// Both rename nothing and answer a Judgment.
// Its Rename renames each finding and records the new name, which neither judges again,
// so a caller can end the start between the judgment and the rename.
//
// Once the start has ended, Check walks the trees again and compares them with the record before it renames anything.
// It renames aside a place the start can write that is new or changed, by its .git entry or a bare layout's HEAD,
// and a redirect path of a recorded git directory that appeared or changed.
// It lists the hook directories and parses the config files again, and a path they now name counts as appeared.
// A new or retargeted symbolic link there is itself renamed, and nothing below it judged.
// So is a directory it cannot read where the start can write it, and a hook directory it cannot list.
// One it cannot read where the start cannot write but a write grant lies below it is a finding that renames nothing.
// So is a symbolic link in a walked directory that leads where the snapshot refuses a link.
// It reads each recorded index again.
// An index it cannot read is renamed.
// A gitlink entry the record lacks whose path in the work tree holds a git place has that place renamed,
// or the index where the place cannot be renamed and the start can write the index.
// One finding names every gitlink entry that has an index renamed.
// It passes over a path at or below a name the caller hands it, except the HEAD directly inside a renamed .git directory.
// Judge judges the record as Check does and renames nothing, for a freeze check;
// its Judgment's Rename passes over the names the record already holds as handed and adds each new one.
// Rerecord takes the record's trees again as the snapshot takes them, after a caller's command changed them.
// It answers each path the snapshot would refuse, an unreadable directory, a link and an index among them, and goes on,
// and the paths it answers join the record's handed names, so no later judgment renames them.
// Locate finds the repository a directory lies in.
// ReadIndexGitlinks reads an index's gitlink paths.
// Both work without git.
// A record's GitDirectories and RedirectPaths answer the git directories and redirect paths it holds.
// The rename is the caller's, so the package itself renames nothing.
// It passes the rename the path of the entry's tree beside each path to rename.
// It reads nothing through git, and runs no git.
package gitcheck
