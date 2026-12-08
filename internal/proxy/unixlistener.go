// unixlistener.go names the lock file that guards the bind of the proxy's unix listener.

package proxy

// UnixLockPath answers the path of the lock file beside the unix socket at socket.
// The bind of the socket holds an exclusive flock on it, so two starts cannot both remove a stale socket file and bind.
func UnixLockPath(socket string) string {
	return socket + ".lock"
}
