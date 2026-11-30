package gitutil

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	gitHTTP "github.com/go-git/go-git/v5/plumbing/transport/http"
)

func TestCloneRefs(t *testing.T) {
	t.Parallel()
	origin := t.TempDir()
	repo, err := git.PlainInitWithOptions(origin, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	})
	if err != nil {
		t.Fatal(err)
	}
	work, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(origin, "plugin.go"), []byte("package plugin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := work.Add("plugin.go"); err != nil {
		t.Fatal(err)
	}
	hash, err := work.Commit("add plugin", &git.CommitOptions{Author: &object.Signature{
		Name: "idelchi", Email: "64003206+idelchi@users.noreply.github.com", When: time.Now(),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateTag("v1", hash, nil); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"", "main", "v1", "missing"} {
		t.Run(ref, func(t *testing.T) {
			t.Parallel()
			target := filepath.Join(t.TempDir(), "clone")
			methods := []authMethod{{"public", noAuth}, {"credential helper", func(string) (transport.AuthMethod, error) {
				t.Error("a readable repository must not invoke credential fallback")
				return nil, errors.New("unexpected credentials")
			}}}
			err := clone(origin, target, ref, methods)
			if ref == "missing" {
				if err == nil || !strings.Contains(err.Error(), `ref "missing" not found`) {
					t.Fatalf("missing ref error = %v", err)
				}
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatalf("failed clone left a target: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := HeadCommit(target)
			if err != nil || got != hash.String() {
				t.Fatalf("HEAD = %s, %v", got, err)
			}
		})
	}
}

func TestCloneAuthenticationFallback(t *testing.T) {
	t.Parallel()
	var authenticated atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); ok && user == "user" && password == "token" {
			authenticated.Store(true)
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	methods := []authMethod{
		{"public", noAuth},
		{"token", func(string) (transport.AuthMethod, error) {
			return &gitHTTP.BasicAuth{Username: "user", Password: "token"}, nil
		}},
		{"credential helper", func(string) (transport.AuthMethod, error) {
			t.Error("an upstream error must not invoke another credential method")
			return nil, errors.New("unexpected credentials")
		}},
	}
	err := clone(server.URL+"/repo.git", filepath.Join(t.TempDir(), "clone"), "main", methods)
	if err == nil || !authenticated.Load() || strings.Contains(err.Error(), "auth exhausted") {
		t.Fatalf("authentication fallback = %v, error = %v", authenticated.Load(), err)
	}
}
