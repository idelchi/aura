package sandbox_test

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/idelchi/aura/pkg/sandbox"
)

func TestPolicy(t *testing.T) {
	if sandbox.ABI() < 7 {
		t.Skip("requires ABI 7")
	}
	if dir := os.Getenv("AURA_TEST_SOCKETS"); dir != "" {
		testRestrictedConnections(t, dir)
		return
	}
	dir := t.TempDir()
	// These listeners exist outside the child's domain.
	for _, addr := range []string{filepath.Join(dir, "allowed"), filepath.Join(dir, "blocked"), "@aura-" + filepath.Base(dir)} {
		l, err := net.Listen("unix", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestPolicy$")
	cmd.Env = append(os.Environ(), "AURA_TEST_SOCKETS="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func testRestrictedConnections(t *testing.T, dir string) {
	// Keep a local listener open on an unlisted port and verify that
	// the kernel rejects access before the request reaches the server.
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	port := uint16(tcp.Addr().(*net.TCPAddr).Port)
	target := uint16(udp.LocalAddr().(*net.UDPAddr).Port)
	spec := sandbox.ExecSpec{LogSubprocesses: true, Restrictions: sandbox.Restrictions{
		ReadOnly: []string{"/"}, AbstractUnix: new(true), Unix: []string{"allowed"},
		Network: sandbox.Network{Bind: sandbox.Ports{TCP: []uint16{0}, UDP: []uint16{0}},
			Connect: sandbox.Ports{TCP: []uint16{port}, UDP: []uint16{target}}},
	}}
	if err := spec.Resolve(dir).Apply(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "forbidden"), nil, 0600); !errors.Is(err, syscall.EACCES) {
		t.Errorf("filesystem write: %v", err)
	}
	dial := func(network, address string, blocked bool) {
		t.Helper()
		c, err := net.DialTimeout(network, address, 2*time.Second)
		if c != nil {
			c.Close()
		}
		if blocked && !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EPERM) || !blocked && err != nil {
			t.Errorf("%s %s blocked=%t: %v", network, address, blocked, err)
		}
	}
	dial("unix", "@aura-"+filepath.Base(dir), true)
	dial("unix", filepath.Join(dir, "allowed"), false)
	dial("unix", filepath.Join(dir, "blocked"), sandbox.ABI() >= 9)
	dial("tcp4", tcp.Addr().String(), false)
	dial("tcp4", "127.0.0.1:12345", true)
	dial("udp4", udp.LocalAddr().String(), false)
	dial("udp4", "127.0.0.1:12345", sandbox.ABI() >= 10)

	for _, proto := range []string{"tcp4", "udp4"} {
		for _, p := range []int{0, 12345} {
			address := "127.0.0.1:" + strconv.Itoa(p)
			var err error
			if proto == "tcp4" {
				var lc net.ListenConfig
				lc.SetMultipathTCP(false) // Landlock covers classic TCP only.
				l, e := lc.Listen(t.Context(), proto, address)
				err = e
				if l != nil {
					l.Close()
				}
			} else {
				l, e := net.ListenPacket(proto, address)
				err = e
				if l != nil {
					l.Close()
				}
			}
			blocked := p != 0 && (proto == "tcp4" || sandbox.ABI() >= 10)
			if blocked && !errors.Is(err, syscall.EACCES) || !blocked && err != nil {
				t.Errorf("%s bind %d blocked=%t: %v", proto, p, blocked, err)
			}
		}
	}
}

func TestStrictPolicy(t *testing.T) {
	spec := sandbox.ExecSpec{Strict: true, Restrictions: sandbox.Restrictions{Signals: new(true), Network: sandbox.Network{Connect: sandbox.Ports{UDP: []uint16{}}}}}
	if err := spec.Check(7); err == nil || !strings.Contains(err.Error(), "UDP") {
		t.Fatalf("missing strict refusal: %v", err)
	}
	if err := spec.Check(10); err != nil {
		t.Fatal(err)
	}
	spec.Strict = false
	if err := spec.Check(7); err != nil {
		t.Fatal(err)
	}
	if s := spec.Status(7); !strings.Contains(s, "Active: signals") || !strings.Contains(s, "Unavailable: UDP") {
		t.Error(s)
	}
}
