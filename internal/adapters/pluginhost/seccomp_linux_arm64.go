package pluginhost

import "golang.org/x/sys/unix"

const auditArch = unix.AUDIT_ARCH_AARCH64

// processCalls start a process and nothing else, of which there are none here.
var processCalls []uint32
