//go:build !windows

package codeexec

import "syscall"

// newSysProcAttr returns a SysProcAttr for Unix-like systems.
// On Unix, no special attributes are needed (HideWindow is Windows-only).
func newSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{}
}
