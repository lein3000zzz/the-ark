package pluginsdk

import (
	"math"
	"runtime/debug"

	"golang.org/x/sys/unix"
)

// stayWithinLimits has the garbage collector work harder before the memory that the plugin may use runs
// out, as the program ends when it does.
func stayWithinLimits() {
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_DATA, &limit); err != nil || limit.Cur == 0 || limit.Cur > math.MaxInt64 {
		return
	}

	const part = 0.8

	debug.SetMemoryLimit(int64(float64(limit.Cur) * part))
}
