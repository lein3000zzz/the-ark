package pluginhost

import "golang.org/x/sys/unix"

const auditArch = unix.AUDIT_ARCH_X86_64

// processCalls start a process and nothing else.
var processCalls = []uint32{unix.SYS_FORK, unix.SYS_VFORK}
