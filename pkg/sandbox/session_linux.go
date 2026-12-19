package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"

	"golang.org/x/sys/unix"
)

// One private socket per invocation keeps concurrent calls and cancellation
// independent. Only the assistant holds the other end of the control socket.
func socketPair() (*os.File, *os.File, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	return os.NewFile(uintptr(fds[0]), "parent"), os.NewFile(uintptr(fds[1]), "child"), nil
}

func (s *Session) attach(child *os.File) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.socket == nil {
		cmd, err := launcherCommand()
		if err != nil {
			return err
		}
		local, remote, err := socketPair()
		if err != nil {
			return err
		}
		defer remote.Close()
		// Terminal interrupts belong to Aura. Cancellation is per request.
		cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
		cmd.Stdin, cmd.Stderr = remote, os.Stderr
		if err := cmd.Start(); err != nil {
			local.Close()
			return err
		}
		s.socket, s.launcher = local, cmd
	}

	err := unix.Sendmsg(int(s.socket.Fd()), []byte{1}, unix.UnixRights(int(child.Fd())), nil, unix.MSG_NOSIGNAL)
	if errors.Is(err, unix.EPIPE) || errors.Is(err, unix.ECONNRESET) {
		// Never replay a tool call. The next invocation can start a fresh domain.
		s.closeLocked()
	}
	return err
}

type toolRequest struct {
	Args, Env []string
	Dir       string
	Stdin     []byte
}

type toolReply struct {
	Stderr  []byte `json:",omitempty"`
	Stdout  []byte `json:",omitempty"`
	Failure string `json:",omitempty"`
}

// Run executes another invocation of this binary, forwarding stderr while
// it runs. Closing the request interrupts the corresponding child only.
func (s *Session) Run(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	req := toolRequest{Args: cmd.Args[1:], Env: cmd.Environ(), Dir: cmd.Dir}
	if cmd.Stdin != nil {
		data, err := io.ReadAll(cmd.Stdin)
		if err != nil {
			return err
		}
		req.Stdin = data
	}
	conn, child, err := socketPair()
	if err != nil {
		return err
	}
	defer conn.Close()
	err = s.attach(child)
	child.Close()
	if err != nil {
		return fmt.Errorf("starting tool in signal domain: %w", err)
	}
	// Shut down both directions to interrupt a blocked read on cancellation.
	fd := int(conn.Fd())
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(done); _ = unix.Shutdown(fd, unix.SHUT_RDWR) })
	defer func() {
		if !stop() {
			<-done
		}
	}()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return err
	}
	dec := json.NewDecoder(conn)
	for {
		var reply toolReply
		if err := dec.Decode(&reply); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("receiving sandbox result: %w", err)
		}
		if len(reply.Stderr) > 0 {
			if cmd.Stderr != nil {
				if _, err := cmd.Stderr.Write(reply.Stderr); err != nil {
					return err
				}
			}
			continue
		}
		if cmd.Stdout != nil {
			if _, err := cmd.Stdout.Write(reply.Stdout); err != nil {
				return err
			}
		}
		if reply.Failure != "" {
			return errors.New(reply.Failure)
		}
		return nil
	}
}

type toolStderr struct{ enc *json.Encoder }

func (w toolStderr) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	return len(data), w.enc.Encode(toolReply{Stderr: data})
}

func serveSession() error {
	// Process-directed signals are checked against the thread group leader.
	// Keep that thread outside the tools' domain so a broad pkill cannot
	// take down the launcher along with its children.
	runtime.LockOSThread()
	if unix.Gettid() != unix.Getpid() {
		return launchLoop()
	}
	done := make(chan error, 1)
	go func() { done <- launchLoop() }()
	return <-done
}

func launchLoop() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// A single locked thread starts all children, even before kernel TSYNC.
	if err := enterSignalDomain(); err != nil {
		return err
	}
	control := make([]byte, unix.CmsgSpace(4))
	for {
		n, size, _, _, err := unix.Recvmsg(0, make([]byte, 1), control, unix.MSG_CMSG_CLOEXEC)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || n == 0 {
			return err
		}
		msgs, err := unix.ParseSocketControlMessage(control[:size])
		if err != nil || len(msgs) != 1 {
			return errors.New("invalid sandbox control message")
		}
		fds, err := unix.ParseUnixRights(&msgs[0])
		if err != nil || len(fds) != 1 {
			return errors.New("missing sandbox request descriptor")
		}
		startTool(exe, os.NewFile(uintptr(fds[0]), "tool"))
	}
}

func startTool(exe string, conn *os.File) {
	var req toolRequest
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		conn.Close()
		return
	}
	enc := json.NewEncoder(conn)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, exe, req.Args...)
	cmd.Env, cmd.Dir = req.Env, req.Dir
	var out bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(req.Stdin), &out, toolStderr{enc}
	cmd.SysProcAttr = childAttributes()
	if err := cmd.Start(); err != nil {
		cancel()
		_ = enc.Encode(toolReply{Failure: err.Error()})
		conn.Close()
		return
	}
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		cancel()
		conn.Close()
	}()
	go func() {
		reply := toolReply{}
		if err := cmd.Wait(); err != nil {
			reply.Failure = err.Error()
		}
		reply.Stdout = out.Bytes()
		_ = enc.Encode(reply)
		// The client closes its end after receiving the final response.
	}()
}
