package pluginhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	megabyte = 1024 * 1024
	// reserved is what the runtime of Go sets aside of the address space without using it. A limit on
	// that alone, at what a plugin can use, would keep every plugin written in Go from starting.
	reserved = 4 * 1024 * megabyte
	maxOpen  = 256

	// The versions of Landlock in which these came.
	abiRefer    = 2
	abiTruncate = 3
	abiNetwork  = 4
	abiDevices  = 5
	abiScopes   = 6
	abiSockets  = 9

	// Of a file there is no more to allow.
	onFiles = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_READ_FILE |
		unix.LANDLOCK_ACCESS_FS_TRUNCATE | unix.LANDLOCK_ACCESS_FS_IOCTL_DEV

	readOnly = unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR
	runnable = readOnly | unix.LANDLOCK_ACCESS_FS_EXECUTE
	// writable is without running what was written, without devices, and without links: the server goes to
	// the socket that the plugin names, and a link could lead it to another.
	writable = readOnly | unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE | unix.LANDLOCK_ACCESS_FS_REFER |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK | unix.LANDLOCK_ACCESS_FS_MAKE_FIFO

	// everything is what the first version knows of.
	everything = unix.LANDLOCK_ACCESS_FS_MAKE_SYM<<1 - 1
)

// shared is what a plugin needs of the system: libraries, certificates, and how to find a host by its name
// or the time in a place. What is not there is left out.
var shared = map[string]uint64{
	"/lib": runnable, "/lib64": runnable, "/usr/lib": runnable, "/usr/lib64": runnable, "/etc/ld.so.cache": readOnly,

	"/etc/ssl/certs": readOnly, "/etc/ssl/cert.pem": readOnly, "/etc/pki/tls/certs": readOnly, "/etc/pki/ca-trust/extracted": readOnly,
	"/usr/share/ca-certificates": readOnly, "/usr/local/share/ca-certificates": readOnly,

	"/etc/resolv.conf": readOnly, "/etc/hosts": readOnly, "/etc/nsswitch.conf": readOnly, "/etc/services": readOnly,
	"/etc/localtime": readOnly, "/usr/share/zoneinfo": readOnly,

	"/dev/null": readOnly | unix.LANDLOCK_ACCESS_FS_WRITE_FILE, "/dev/zero": readOnly, "/dev/urandom": readOnly, "/dev/random": readOnly,
}

// landlockVersion is 0 where the kernel does not have it, or a container does not let it through.
func landlockVersion() int {
	version, _, err := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if err != 0 {
		return 0
	}

	return int(version)
}

func sandboxAvailable() bool { return landlockVersion() > 0 && filterAvailable() }

// protectSelf keeps other programs of the same user from reading the memory and the environment of this
// one, where the secrets are. A plugin that is locked in cannot do that in any case.
func protectSelf() { _ = unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }

// command returns what starts a plugin.
func command(order order) (*exec.Cmd, error) {
	told, err := json.Marshal(order)
	if err != nil {
		return nil, fmt.Errorf("encode the order: %w", err)
	}

	// The program that runs, also if the file was replaced since.
	return &exec.Cmd{Path: "/proc/self/exe", Args: []string{launcherName, string(told)}}, nil
}

// become turns this process into the plugin.
func become(order order) error {
	// What is given up counts for the thread alone, and it is the one that goes on.
	runtime.LockOSThread()

	// Nothing it runs gets any rights that it does not have itself.
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("give up new privileges: %w", err)
	}

	if order.Sandbox {
		if err := lockIn(order); err != nil {
			return fmt.Errorf("lock it in: %w", err)
		}
	}

	// Also without a sandbox, as far as the system can: it was allowed to do without one.
	if err := filterCalls(order.Network); err != nil && order.Sandbox {
		return fmt.Errorf("lock it in: %w", err)
	}

	// What it had in its memory must not end up in a file. This is the one of the package syscall, which
	// otherwise puts back the limit on files.
	for limit, value := range map[int]uint64{unix.RLIMIT_CORE: 0, unix.RLIMIT_NOFILE: maxOpen} {
		if err := syscall.Setrlimit(limit, &syscall.Rlimit{Cur: value, Max: value}); err != nil {
			return fmt.Errorf("set limit %d: %w", limit, err)
		}
	}

	memory := uint64(max(order.MemoryMB, 0)) * megabyte

	return replace(order.Program, unix.Rlimit{Cur: memory, Max: memory}, unix.Rlimit{Cur: memory + reserved, Max: memory + reserved})
}

// replace limits the memory and runs the plugin in the place of this program. This program may well have
// more than the plugin can, and would break down with the next bit of memory that it asks for. So
// everything is at hand before the limits count, and nothing but the kernel is asked for anything after.
func replace(program string, data, space unix.Rlimit) error {
	path, err := unix.BytePtrFromString(program)
	if err != nil {
		return fmt.Errorf("run it: %w", err)
	}

	arguments, err := syscall.SlicePtrFromStrings([]string{program})
	if err != nil {
		return fmt.Errorf("run it: %w", err)
	}

	environment, err := syscall.SlicePtrFromStrings(os.Environ())
	if err != nil {
		return fmt.Errorf("run it: %w", err)
	}

	// Nor does anything else in this program ask for memory: nothing is left to clean up, and the only
	// processor is the one that this runs on, which a raw call does not give up.
	debug.SetGCPercent(-1)
	runtime.GC()
	runtime.GOMAXPROCS(1)

	_, _, limited := unix.RawSyscall6(unix.SYS_PRLIMIT64, 0, unix.RLIMIT_DATA, uintptr(unsafe.Pointer(&data)), 0, 0, 0)
	if limited == 0 {
		_, _, limited = unix.RawSyscall6(unix.SYS_PRLIMIT64, 0, unix.RLIMIT_AS, uintptr(unsafe.Pointer(&space)), 0, 0, 0)
	}

	if limited != 0 {
		return fmt.Errorf("limit its memory: %w", limited)
	}

	_, _, failed := unix.RawSyscall(unix.SYS_EXECVE, uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&arguments[0])),
		uintptr(unsafe.Pointer(&environment[0])))

	return fmt.Errorf("run it: %w", failed)
}

// lockIn takes away the file system but for what a plugin needs, and the network unless it may use it.
func lockIn(order order) error {
	version := landlockVersion()
	if version == 0 {
		return errors.New("this system has no Landlock")
	}

	rules := unix.LandlockRulesetAttr{Handled_access_fs: everything}

	if version >= abiRefer {
		rules.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_REFER
	}

	if version >= abiTruncate {
		rules.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}

	if version >= abiNetwork && !order.Network {
		rules.Handled_access_net = unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP
	}

	if version >= abiDevices {
		rules.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}

	if version >= abiSockets {
		rules.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	}

	if version >= abiScopes {
		// Neither the abstract sockets nor the processes of others.
		rules.Scoped = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
	}

	set, _, failed := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&rules)), unsafe.Sizeof(rules), 0)
	if failed == unix.EINVAL && rules.Handled_access_fs&unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX != 0 {
		// Rather all but the newest than none at all.
		rules.Handled_access_fs &^= unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
		set, _, failed = unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&rules)), unsafe.Sizeof(rules), 0)
	}

	if failed != 0 {
		return fmt.Errorf("create the rules: %w", failed)
	}

	defer func() { _ = unix.Close(int(set)) }()

	for path, access := range shared {
		if err := allow(int(set), path, access&rules.Handled_access_fs); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	if err := allow(int(set), order.Dir, runnable&rules.Handled_access_fs); err != nil {
		return err
	}

	if err := allow(int(set), order.Scratch, writable&rules.Handled_access_fs); err != nil {
		return err
	}

	if _, _, failed := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, set, 0, 0); failed != 0 {
		return fmt.Errorf("apply the rules: %w", failed)
	}

	return nil
}

// allow adds a file or a directory, and what is below it, to the rules.
func allow(set int, path string, access uint64) error {
	file, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("allow %s: %w", path, err)
	}
	defer func() { _ = unix.Close(file) }()

	var info unix.Stat_t
	if err := unix.Fstat(file, &info); err != nil {
		return fmt.Errorf("allow %s: %w", path, err)
	}

	if info.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &= onFiles
	}

	rule := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(file)} //nolint:gosec // G115: files have small numbers.

	if _, _, failed := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(set), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&rule)), 0, 0, 0); failed != 0 {
		return fmt.Errorf("allow %s: %w", path, failed)
	}

	return nil
}
