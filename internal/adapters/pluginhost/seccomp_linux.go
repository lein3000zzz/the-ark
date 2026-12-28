//go:build linux && (amd64 || arm64)

package pluginhost

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Where things are in what the kernel shows a filter of a call. Of an argument, only the lower half is
// looked at, which is all that the kernel reads of those that matter here.
const (
	callNumber   = 0
	callArch     = 4
	callArgument = 16
	argumentSize = 8

	// newABI is where the numbers of x32 begin on amd64, which are other names for the same calls.
	newABI = 0x40000000

	socketKind = 0xf
)

const (
	pass    = uint32(unix.SECCOMP_RET_ALLOW)
	ending  = uint32(unix.SECCOMP_RET_KILL_PROCESS)
	refusal = uint32(unix.SECCOMP_RET_ERRNO)
)

func failing(with unix.Errno) uint32 { return refusal | uint32(with) } //nolint:gosec // G115: they have small numbers.

// filter is a program that the kernel asks about every call.
type filter []unix.SockFilter

func (f *filter) load(offset uint32) {
	*f = append(*f, unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset})
}

func (f *filter) end(with uint32) {
	*f = append(*f, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: with})
}

// unless skips the next few instructions unless a comparison holds.
func (f *filter) unless(compare uint16, value uint32, skip uint8) {
	*f = append(*f, unix.SockFilter{Code: unix.BPF_JMP | compare | unix.BPF_K, K: value, Jf: skip})
}

// when skips the next few instructions if what was loaded is a value.
func (f *filter) when(value uint32, skip uint8) {
	*f = append(*f, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: value, Jt: skip})
}

// deny has calls fail whatever they are about.
func (f *filter) deny(with unix.Errno, calls ...uint32) {
	for _, call := range calls {
		f.load(callNumber)
		f.unless(unix.BPF_JEQ, call, 1)
		f.end(failing(with))
	}
}

// only has a call fail unless one of its arguments, or some of the bits of it, is a value.
func (f *filter) only(with unix.Errno, call, argument, mask, value uint32) {
	f.load(callNumber)
	f.unless(unix.BPF_JEQ, call, 4)
	f.load(callArgument + argument*argumentSize)
	*f = append(*f, unix.SockFilter{Code: unix.BPF_ALU | unix.BPF_AND | unix.BPF_K, K: mask})
	f.when(value, 1)
	f.end(failing(with))
}

// callFilter is what Landlock does not cover. The plugin runs as the same user as this server, so the
// kernel would let it change the limits and the priority of the server, and end it. It cannot start
// processes either: the limit on its memory is for each, and some would outlive it. Threads are fine.
func callFilter(network bool) filter {
	self, whole := uint32(os.Getpid()), ^uint32(0) //nolint:gosec // G115: a process has a small number.

	var f filter

	// The numbers below are those of one kind of processor.
	f.load(callArch)
	f.when(auditArch, 1)
	f.end(ending)
	f.load(callNumber)
	f.unless(unix.BPF_JGE, newABI, 1)
	f.end(ending)

	f.deny(unix.EPERM, processCalls...)
	f.only(unix.EPERM, unix.SYS_CLONE, 0, unix.CLONE_THREAD, unix.CLONE_THREAD)
	// Its flags are in the memory, where a filter cannot look. Whoever gets this answer uses clone.
	f.deny(unix.ENOSYS, unix.SYS_CLONE3)
	// This one makes calls that no filter sees.
	f.deny(unix.ENOSYS, unix.SYS_IO_URING_SETUP)

	f.deny(unix.EPERM,
		unix.SYS_SETSID, unix.SYS_SETPGID, unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV,
		unix.SYS_TKILL, unix.SYS_PIDFD_SEND_SIGNAL, unix.SYS_PIDFD_GETFD, unix.SYS_SETPRIORITY, unix.SYS_IOPRIO_SET,
		unix.SYS_SCHED_SETAFFINITY, unix.SYS_SCHED_SETSCHEDULER, unix.SYS_SCHED_SETPARAM, unix.SYS_SCHED_SETATTR,
	)
	f.only(unix.EPERM, unix.SYS_PRLIMIT64, 0, whole, 0)

	for _, call := range []uint32{unix.SYS_KILL, unix.SYS_TGKILL, unix.SYS_RT_SIGQUEUEINFO, unix.SYS_RT_TGSIGQUEUEINFO} {
		f.only(unix.EPERM, call, 0, whole, self)
	}

	if !network {
		// It has to listen on a socket of its own, and nothing else.
		f.only(unix.EACCES, unix.SYS_SOCKET, 0, whole, unix.AF_UNIX)
		f.only(unix.EACCES, unix.SYS_SOCKET, 1, socketKind, unix.SOCK_STREAM)
		f.deny(unix.EACCES, unix.SYS_CONNECT)
	}

	f.end(pass)

	return f
}

// filterCalls applies the filter to this thread, and to the plugin that takes its place.
func filterCalls(network bool) error {
	instructions := callFilter(network)
	program := unix.SockFprog{Len: uint16(len(instructions)), Filter: &instructions[0]} //nolint:gosec // G115: there are not that many.

	if _, _, failed := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&program))); failed != 0 {
		return fmt.Errorf("filter its calls: %w", failed)
	}

	return nil
}

// filterAvailable says whether the kernel has what the filter needs, and lets it be used.
func filterAvailable() bool {
	action := ending
	_, _, failed := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_GET_ACTION_AVAIL, 0, uintptr(unsafe.Pointer(&action)))

	return failed == 0
}
