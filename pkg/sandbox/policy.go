package sandbox

import (
	"fmt"
	"strings"

	"github.com/landlock-lsm/go-landlock/landlock"
	ll "github.com/landlock-lsm/go-landlock/landlock/syscall"

	"github.com/idelchi/godyl/pkg/path/file"
)

// Restrictions describes one sandbox. An omitted port or socket list leaves that
// operation unrestricted. An explicit empty list denies all of that operation.
// Preserve the distinction in JSON when passing the policy to a child.
type Restrictions struct {
	ReadOnly     []string `yaml:"ro" json:"ro"`
	ReadWrite    []string `yaml:"rw" json:"rw"`
	Signals      *bool    `yaml:"signals" json:"signals"`
	AbstractUnix *bool    `yaml:"abstract_unix" json:"abstract_unix"`
	Unix         []string `yaml:"unix" json:"unix"`
	Network      Network  `yaml:"network" json:"network"`
}

// Network controls each direction and protocol independently.
type Network struct {
	Connect Ports `yaml:"connect" json:"connect"`
	Bind    Ports `yaml:"bind" json:"bind"`
}

// Ports lists allowed port numbers. UDP connect also covers unconnected sends.
type Ports struct {
	TCP []uint16 `yaml:"tcp" json:"tcp"`
	UDP []uint16 `yaml:"udp" json:"udp"`
}

// ABI returns the available Landlock ABI, or zero if unavailable.
func ABI() int {
	abi, err := ll.LandlockGetABIVersion()
	if err != nil {
		return 0
	}
	return abi
}

// Resolve expands paths relative to the process being confined.
func (spec ExecSpec) Resolve(workDir string) *Sandbox {
	sb := &Sandbox{WorkDir: workDir, spec: spec}
	sb.AddReadOnly(spec.ReadOnly...)
	sb.AddReadWrite(spec.ReadWrite...)
	return sb
}

// A plan describes the same rights for enforcement, diagnostics and strict validation.
type plan struct {
	config  landlock.Config
	rules   []landlock.Rule
	active  []string
	missing []string
}

func (p *plan) supports(abi, minimum int, name string) bool {
	if abi < minimum {
		p.missing = append(p.missing, fmt.Sprintf("%s (needs ABI %d)", name, minimum))
		return false
	}

	p.active = append(p.active, name)
	return true
}

func (spec ExecSpec) plan(abi int) plan {
	var p plan
	p.config.HandledAccessFS = landlock.V5.HandledAccessFS
	if abi == 0 {
		p.missing = append(p.missing, "filesystem (Landlock unavailable)")
	} else if abi < 5 {
		p.missing = append(p.missing, "full filesystem policy (needs ABI 5)")
		p.config = p.config.BestEffort()
	}

	if spec.Signals != nil && *spec.Signals && p.supports(abi, 6, "signals") {
		p.config.Scoped |= ll.ScopeSignal
	}
	if spec.AbstractUnix != nil && *spec.AbstractUnix && p.supports(abi, 6, "abstract Unix sockets") {
		p.config.Scoped |= ll.ScopeAbstractUnixSocket
	}
	if spec.LogSubprocesses && p.supports(abi, 7, "subprocess audit logging") {
		p.config = p.config.EnableLoggingForSubprocesses()
	}
	if spec.Unix != nil && p.supports(abi, 9, fmt.Sprintf("Unix sockets %q", spec.Unix)) {
		p.config.HandledAccessFS |= ll.AccessFSResolveUnix
	}

	n := spec.Network
	for _, op := range []struct {
		name  string
		ports []uint16
		abi   int
		right landlock.AccessNetSet
		allow func(uint16) landlock.NetRule
	}{
		{"classic TCP connect", n.Connect.TCP, 4, ll.AccessNetConnectTCP, landlock.ConnectTCP},
		{"classic TCP bind", n.Bind.TCP, 4, ll.AccessNetBindTCP, landlock.BindTCP},
		{"UDP connect/send", n.Connect.UDP, 10, ll.AccessNetConnectSendUDP, landlock.ConnectSendUDP},
		{"UDP bind", n.Bind.UDP, 10, ll.AccessNetBindUDP, landlock.BindUDP},
	} {
		if op.ports == nil || !p.supports(abi, op.abi, fmt.Sprintf("%s %v", op.name, op.ports)) {
			continue
		}
		p.config.HandledAccessNet |= op.right
		for _, port := range op.ports {
			p.rules = append(p.rules, op.allow(port))
		}
	}
	return p
}

// UnsupportedPolicy reports requested rights missing from a strict sandbox.
type UnsupportedPolicy struct {
	ABI     int
	Missing string
}

func (e *UnsupportedPolicy) Error() string {
	return fmt.Sprintf("strict sandbox: Landlock ABI %d cannot enforce %s", e.ABI, e.Missing)
}

// Unavailable names requested restrictions that the kernel cannot apply.
func (spec ExecSpec) Unavailable(abi int) string {
	return strings.Join(spec.plan(abi).missing, ", ")
}

// Check fails before launching any tools when the requested policy cannot be enforced.
func (spec ExecSpec) Check(abi int) error {
	if spec.Strict {
		if missing := spec.Unavailable(abi); missing != "" {
			return &UnsupportedPolicy{ABI: abi, Missing: missing}
		}
	}
	return nil
}

// Status reports exactly which optional restrictions the kernel can apply.
func (spec ExecSpec) Status(abi int) string {
	p := spec.plan(abi)
	mode := "best effort"
	if spec.Strict {
		mode = "strict"
	}
	status := fmt.Sprintf("Landlock ABI %d (%s)", abi, mode)
	if abi == 0 {
		status = "Landlock unavailable (" + mode + ")"
	}
	if len(p.active) > 0 {
		status += "\nActive: " + strings.Join(p.active, ", ")
	}
	if len(p.missing) > 0 {
		status += "\nUnavailable: " + strings.Join(p.missing, ", ")
	}
	if spec.Network.Bind.TCP != nil || spec.Network.Connect.TCP != nil {
		status += "\nTCP port rules do not cover Multipath TCP."
	}
	return status
}

func (s *Sandbox) unixRules() []landlock.Rule {
	var rules []landlock.Rule
	for _, path := range s.spec.Unix {
		f := file.New(path).Expanded()
		if !f.IsAbs() {
			f = file.New(s.WorkDir, f.Path())
		}
		rules = append(rules, landlock.PathAccess(ll.AccessFSResolveUnix, f.Path()))
	}
	return rules
}
