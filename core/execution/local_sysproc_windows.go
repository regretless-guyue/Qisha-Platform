//go:build windows

package execution

import "syscall"

func localSysProcAttr() *syscall.SysProcAttr {
	// CREATE_NO_WINDOW keeps CLI tools from flashing console windows when the
	// server runs as a background process.
	return &syscall.SysProcAttr{CreationFlags: 0x08000000}
}
