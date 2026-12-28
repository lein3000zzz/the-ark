package pluginhost

import (
	"encoding/json"
	"fmt"
	"os"
)

// launcherName is the name under which this very program starts itself again to become a plugin. What a
// program may do has to be given up by itself, after it was started and before the plugin takes its place.
const launcherName = "ark-plugin-launcher"

// order is what the launcher is told. There is no secret in it, as everyone on the system can read it.
type order struct {
	// Program is what to run, Dir the directory of the plugin, and Scratch where it can write.
	Program string `json:"program"`
	Dir     string `json:"dir"`
	Scratch string `json:"scratch"`
	// MemoryMB is how much memory it can use.
	MemoryMB int `json:"memory_mb"`
	// Sandbox says whether to lock it in, and Network whether it can connect to others then.
	Sandbox bool `json:"sandbox"`
	Network bool `json:"network"`
}

// IsLauncher says whether this process was started to become a plugin. If so, main has to call Launch
// before anything else.
func IsLauncher() bool { return len(os.Args) == 2 && os.Args[0] == launcherName }

// Launch gives up what a plugin must not have, and becomes the plugin. It returns only if that fails, with
// what to exit with.
func Launch() int {
	var order order

	err := json.Unmarshal([]byte(os.Args[1]), &order)
	if err == nil {
		err = become(order)
	}

	fmt.Fprintln(os.Stderr, "the plugin cannot be started:", err)

	return 1
}
