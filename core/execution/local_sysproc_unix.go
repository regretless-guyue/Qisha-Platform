//go:build !windows

package execution

import "syscall"

func localSysProcAttr() *syscall.SysProcAttr {
	return nil
}
