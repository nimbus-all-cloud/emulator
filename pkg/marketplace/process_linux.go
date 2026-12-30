//go:build linux

package marketplace

import (
	"os/exec"
	"syscall"
)

func configureCommandProcess(command *exec.Cmd, resources runCgroup) error {
	attributes := &syscall.SysProcAttr{Setpgid: true}
	if resources != nil && resources.FD() >= 0 {
		attributes.UseCgroupFD = true
		attributes.CgroupFD = resources.FD()
	}
	command.SysProcAttr = attributes
	return nil
}
