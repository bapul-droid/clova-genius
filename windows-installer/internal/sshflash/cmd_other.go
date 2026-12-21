//go:build !windows

package sshflash

import "os/exec"

func hideSubprocessWindow(_ *exec.Cmd) {}
