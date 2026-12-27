// Package buildinfo says which build is running. Release builds set the variables with
// -ldflags; any other build falls back to what the Go toolchain recorded.
package buildinfo

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// Name is the application's name, as people see it.
const Name = "The Ark"

// Set with -ldflags "-X github.com/lein3000zzz/the-ark/internal/buildinfo.Version=1.2.3".
var (
	Version   = "dev"
	Commit    = ""
	BuildDate = ""
)

const unknown = "unknown"

// Info describes one build.
type Info struct {
	Version   string
	Commit    string
	BuildDate string
	GoVersion string
}

// Get returns the running build.
func Get() Info {
	info := Info{
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
	}

	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch {
			case setting.Key == "vcs.revision" && info.Commit == "":
				info.Commit = setting.Value
			case setting.Key == "vcs.time" && info.BuildDate == "":
				info.BuildDate = setting.Value
			}
		}
	}

	if info.Version == "" {
		info.Version = "dev"
	}

	if info.Commit == "" {
		info.Commit = unknown
	}

	if info.BuildDate == "" {
		info.BuildDate = unknown
	}

	return info
}

func (i Info) String() string {
	return fmt.Sprintf("%s %s (commit %s, built %s, %s)", Name, i.Version, i.Commit, i.BuildDate, i.GoVersion)
}
