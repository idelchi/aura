package sandbox_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/idelchi/aura/pkg/sandbox"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == sandbox.SessionArg {
		sandbox.SessionMain()
		return
	}
	os.Exit(m.Run())
}

// Signal 0 checks permission without delivering a signal. Each tool enters a
// separate filesystem layer inside the shared session domain.
func TestSignalSession(t *testing.T) {
	if sandbox.ABI() < 6 {
		t.Skip("signal scoping requires ABI 6")
	}
	if parent := os.Getenv("AURA_TEST_PARENT"); parent != "" {
		sb := &sandbox.Sandbox{}
		sb.AddReadOnly("/")
		sb.AddReadWrite("/dev/null")
		if err := sb.Apply(); err != nil {
			t.Fatal(err)
		}
		pid, _ := strconv.Atoi(parent)
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.EPERM) {
			t.Fatalf("signal to Aura: %v", err)
		}
		if err := syscall.Kill(os.Getppid(), 0); !errors.Is(err, syscall.EPERM) {
			t.Fatalf("signal to launcher: %v", err)
		}
		target := os.Getenv("AURA_TEST_TARGET")
		if target == "" {
			cmd := exec.Command("sleep", "25")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			fmt.Print(cmd.Process.Pid)
			os.Exit(0)
		}
		pid, err := strconv.Atoi(target)
		if err != nil {
			t.Fatal(err)
		}
		err = syscall.Kill(pid, 0)
		if os.Getenv("AURA_TEST_OTHER") == "true" {
			if !errors.Is(err, syscall.EPERM) {
				t.Fatalf("signal across sessions: %v", err)
			}
		} else if err != nil {
			t.Fatalf("signal inside session: %v", err)
		}
		return
	}
	var session, other sandbox.Session
	defer session.Close()
	defer other.Close()
	run := func(s *sandbox.Session, target string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := exec.Command(os.Args[0], "-test.run=^TestSignalSession$")
		cmd.Env = append(os.Environ(), fmt.Sprintf("AURA_TEST_PARENT=%d", os.Getpid()), "AURA_TEST_TARGET="+target, fmt.Sprintf("AURA_TEST_OTHER=%v", s == &other))
		cmd.Stdout, cmd.Stderr = &out, os.Stderr
		if err := s.Run(t.Context(), cmd); err != nil {
			t.Fatalf("%v: %s", err, &out)
		}
		return out.String()
	}
	target := run(&session, "")
	pid, err := strconv.Atoi(target)
	if err != nil || pid <= 1 {
		t.Fatalf("invalid pid %q", target)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	run(&session, target)
	run(&other, target)
}

func TestSessionCancellation(t *testing.T) {
	if sandbox.ABI() < 6 {
		t.Skip("signal scoping requires ABI 6")
	}
	if os.Getenv("AURA_TEST_WAIT") != "" {
		fmt.Fprintln(os.Stderr, "ready")
		time.Sleep(15 * time.Second)
		return
	}
	var s sandbox.Session
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	slow := exec.Command(os.Args[0], "-test.run=^TestSessionCancellation$")
	slow.Env = append(os.Environ(), "AURA_TEST_WAIT=1")
	slow.Stderr = w
	result := make(chan error, 1)
	go func() {
		result <- s.Run(ctx, slow)
		w.Close()
	}()
	if line, err := bufio.NewReader(r).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("streamed stderr: %q, %v", line, err)
	}
	// A second call must finish while the first is still running.
	if err := s.Run(ctx, exec.Command(os.Args[0], "-test.run=^TestStrictPolicy$")); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled tool: %v", err)
	}
	if err := s.Run(t.Context(), exec.Command(os.Args[0], "-test.run=^TestStrictPolicy$")); err != nil {
		t.Fatalf("after cancellation: %v", err)
	}
}
