//go:build windows

package sshflash

import (
	"os/exec"
	"syscall"
)

const createNoWindowFlag = 0x08000000

func hideSubprocessWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindowFlag,
	}
}
