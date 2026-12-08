// kernel_test.go covers the kernel checks' judgements of the Landlock ABI answer and of the terminal input setting.

package landlock_test

import (
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/landlock"
)

func TestCheckKernelRefusesBelowLandlockABI9(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		abi     int
		err     error
		wantAll []string
	}{
		{"LandlockDisabled", 0, syscall.EOPNOTSUPP, []string{"Landlock", "disabled", "Linux 7.1"}},
		{"LandlockAbsent", 0, syscall.ENOSYS, []string{"Landlock", "absent", "Linux 7.1"}},
		{"AbiEightRefused", 8, nil, []string{"ABI 8", "ABI 9", "Linux 7.1"}},
		{"AbiNinePasses", 9, nil, nil},
		{"AbiElevenPasses", 11, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := landlock.CheckKernel(tt.abi, tt.err)
			if tt.wantAll == nil {
				if err != nil {
					t.Errorf("CheckKernel(%d, %v) = %v; want nil", tt.abi, tt.err, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckKernel(%d, %v) = nil; want a refusal", tt.abi, tt.err)
			}
			for _, want := range tt.wantAll {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("CheckKernel(%d, %v) = %q; want it to name %q", tt.abi, tt.err, err, want)
				}
			}
		})
	}
}

func TestCheckLegacyTIOCSTIRefusesAnythingButZero(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		value   string
		wantAll []string
	}{
		{"TerminalInputOff", "0", nil},
		{"TerminalInputOn", "1", []string{"dev.tty.legacy_tiocsti", "root"}},
		{"TerminalInputUnread", "", []string{"dev.tty.legacy_tiocsti", "root"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := landlock.CheckLegacyTIOCSTI(tt.value)
			if (err == nil) != (tt.wantAll == nil) {
				t.Fatalf("CheckLegacyTIOCSTI(%q) = %v; want a refusal %v", tt.value, err, tt.wantAll != nil)
			}
			for _, want := range tt.wantAll {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("CheckLegacyTIOCSTI(%q) = %q; want it to name %q", tt.value, err, want)
				}
			}
		})
	}
}
