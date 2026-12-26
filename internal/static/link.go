//go:build cgo

// link.go tells the linker to leave out shared libraries when Go uses the C compiler.
// Without the C compiler, Go makes such programs by itself.

package static

// #cgo LDFLAGS: -static
import "C"
