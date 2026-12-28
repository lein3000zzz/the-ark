package pluginhost

import (
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// ofItsOwn puts a process into a group with whatever it starts, and has it end along with this one.
func ofItsOwn(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// watch notices the end of the process by itself. go-plugin only waits for it once nobody has its output
// open any more, which something that the plugin has started may do for as long as it likes.
func (p *process) watch() {
	go func() {
		for {
			err := unix.Waitid(unix.P_PID, p.pid, nil, unix.WEXITED|unix.WNOWAIT, nil)
			if !errors.Is(err, unix.EINTR) {
				break
			}
		}

		killGroup(p.pid)
		p.over()
	}()
}

// killGroup ends a process and whatever is in its group. The number is not given to another as long as
// nobody has waited for the process.
func killGroup(pid int) { _ = unix.Kill(-pid, unix.SIGKILL) }

// finished is what Wait has to wait for before it takes the end of the process.
func (p *process) finished() <-chan struct{} { return p.ended }
