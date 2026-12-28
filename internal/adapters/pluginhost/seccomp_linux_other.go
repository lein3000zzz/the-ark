//go:build linux && !amd64 && !arm64

package pluginhost

import "errors"

// Nobody has written down the numbers of the calls for any other processor yet.

func filterCalls(bool) error { return errors.New("there is no filter for this processor") }

func filterAvailable() bool { return false }
