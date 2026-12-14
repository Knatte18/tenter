// Package approval keeps the approvals of config directories: what a person accepted, and a start compares against.
//
// The store holds one entry per config directory.
// An entry records a copy of the directory's files, their content hash, the commit and the time.
// It also records the report of the layers enforced at the approval.
// An entry is one directory, built beside the store and swapped in whole,
// so a reader sees the old entry or the new one.
// The check refuses a directory with no entry, one whose files hash differently,
// and a start that lacks a layer the approval had.
// A standing approval passes files that hash differently, and answers their change.
// The start records that change as one line of a log beside the store, and the entry's copy then moves to the new files.
// The store also lists the directories approved as standing, which a start keeps out of its program's write grants.
// Tests set StoreForTests to keep their entries out of the user's store.
// They set LandlockABIForTests to report this machine as one whose kernel lacks Landlock.
//
// The report of this machine says which layers it enforces now.
// Probe children are the running binary started again.
// They find whether the namespaces and a private /proc can be made, and whether the caller already runs confined.
// A confined caller whose uid map shows a user namespace below the initial one starts nested in another tenter start,
// and its report counts the namespaces and the private /proc as the outer start's.
//
// The store guards against the confined program only while Landlock keeps that program from writing it,
// and the terminal layer keeps it from typing into the caller's shell.
// Code that runs unconfined as the user can write the store as any other file of the user's.
package approval
