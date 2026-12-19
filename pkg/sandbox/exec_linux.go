package sandbox

import (
	"fmt"
	"runtime"
	"syscall"

	"github.com/landlock-lsm/go-landlock/landlock"
	ll "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"golang.org/x/sys/unix"
)

// childAttributes isolates the launcher in its own process group and kills it with its parent.
func childAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// replaceProcess executes path in place of the current process; confinement is inherited.
func replaceProcess(path string, argv, env []string) error {
	return syscall.Exec(path, argv, env)
}

// KillGroup kills the process group led by pid.
func KillGroup(pid int) error {
	return syscall.Kill(-pid, syscall.SIGKILL)
}

// enterSignalDomain confines only this launcher thread. Never unlock it:
// exiting its goroutine retires the thread instead of returning it to Go's pool.
func enterSignalDomain() error {
	cfg := landlock.Config{Scoped: ll.ScopeSignal}
	fd, flags, err := cfg.NewRulesetFD()
	if err != nil {
		return fmt.Errorf("creating signal domain: %w", err)
	}
	defer syscall.Close(fd)

	runtime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("setting no_new_privs: %w", err)
	}
	if err := ll.LandlockRestrictSelf(fd, flags); err != nil {
		return fmt.Errorf("entering signal domain: %w", err)
	}
	return nil
}
