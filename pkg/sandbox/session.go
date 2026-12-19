package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
)

// SessionArg selects the private signal-domain launcher before CLI setup.
const SessionArg = "__aura-sandbox-session"

// Session owns a private launcher. Its children share a signal domain so
// later tools can stop servers started by earlier ones. Aura stays outside.
type Session struct {
	mu       sync.Mutex
	launcher *exec.Cmd
	socket   *os.File
}

// Close drops the control socket, causing the launcher to exit.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
}

func (s *Session) closeLocked() {
	if s.socket != nil {
		s.socket.Close()
		s.socket = nil
		_ = s.launcher.Wait()
	}
}

// SessionMain runs the signal-domain launcher. No socket is published.
func SessionMain() {
	if err := serveSession(); err != nil {
		launchFailure("signal domain: %v", err)
	}
}

// launcherCommand uses the same executable as the regular tool re-exec.
func launcherCommand() (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("finding sandbox launcher: %w", err)
	}
	return exec.Command(exe, SessionArg), nil
}
