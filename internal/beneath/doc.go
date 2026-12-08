// Package beneath opens a path under a root and follows no symbolic link on the way.
// It opens only on Linux, where openat2 resolves the path; elsewhere every open fails.
package beneath
