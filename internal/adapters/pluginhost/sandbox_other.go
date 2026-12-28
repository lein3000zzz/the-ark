//go:build !linux

package pluginhost

import (
	"errors"
	"os/exec"
)

func sandboxAvailable() bool { return false }

func protectSelf() {}

// command starts the plugin directly, as there is nothing that it could be locked in with.
func command(order order) (*exec.Cmd, error) {
	return &exec.Cmd{Path: order.Program, Args: []string{order.Program}}, nil
}

func become(order) error { return errors.New("this needs Linux") }
