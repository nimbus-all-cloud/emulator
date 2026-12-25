//go:build !linux

package marketplace

import (
	"errors"
	"os/exec"
	"syscall"
)

func configureCommandProcess(command *exec.Cmd, resources runCgroup) error {
	if resources != nil && resources.FD() >= 0 {
		return errors.New("atomic cgroup process placement requires Linux")
	}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return nil
}
