//go:build !linux

package pluginhost

import (
	"os"
	"os/exec"
)

func ofItsOwn(*exec.Cmd) {}

// watch leaves it to Wait to notice the end.
func (p *process) watch() {}

func killGroup(pid int) {
	if process, err := os.FindProcess(pid); err == nil {
		_ = process.Kill()
	}
}

// finished is what Wait has to wait for before it takes the end of the process: nothing.
func (p *process) finished() <-chan struct{} {
	none := make(chan struct{})
	close(none)

	return none
}
