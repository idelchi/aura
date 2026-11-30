package gitutil

import (
	"errors"
	"fmt"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"

	"github.com/idelchi/godyl/pkg/path/folder"
)

// Clone clones a git repository into target with the auth chain.
// ref is optional (branch or tag name); empty means default branch.
func Clone(repoURL, target, ref string) error {
	return clone(repoURL, target, ref, authChain(repoURL))
}

func clone(repoURL, target, ref string, methods []authMethod) error {
	var lastErr error

	for _, m := range methods {
		auth, err := m.fn(repoURL)
		if err != nil {
			lastErr = fmt.Errorf("%s: %w", m.name, err)

			continue
		}

		opts := &git.CloneOptions{URL: repoURL, Auth: auth}
		if ref != "" {
			opts.ReferenceName = plumbing.NewBranchReferenceName(ref)
			opts.SingleBranch = true
		}

		_, err = git.PlainClone(target, false, opts)
		if ref != "" && missingReference(err) {
			// Authentication succeeded, but this may be a tag instead of a branch.
			opts.ReferenceName = plumbing.NewTagReferenceName(ref)

			folder.New(target).Remove()

			_, err = git.PlainClone(target, false, opts)
			if missingReference(err) {
				folder.New(target).Remove()

				return fmt.Errorf("ref %q not found in %s (no branch or tag): %w", ref, repoURL, err)
			}
		}

		if err != nil {
			if !errors.Is(err, transport.ErrAuthenticationRequired) &&
				!errors.Is(err, transport.ErrAuthorizationFailed) &&
				!errors.Is(err, transport.ErrRepositoryNotFound) {
				return fmt.Errorf("clone: %w", err)
			}

			lastErr = fmt.Errorf("%s: %w", m.name, err)

			folder.New(target).Remove()

			continue
		}

		return nil
	}

	return fmt.Errorf("auth exhausted: %w", lastErr)
}

func missingReference(err error) bool {
	return errors.Is(err, plumbing.ErrReferenceNotFound) || errors.Is(err, git.NoMatchingRefSpecError{})
}

// Pull fetches and pulls the latest changes for an existing git repo.
// Returns the old and new commit hashes.
func Pull(dir, repoURL string) (oldCommit, newCommit string, err error) {
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return "", "", fmt.Errorf("opening repo at %s: %w", dir, err)
	}

	head, err := repo.Head()
	if err != nil {
		return "", "", fmt.Errorf("reading HEAD: %w", err)
	}

	oldCommit = head.Hash().String()
	if !head.Name().IsBranch() {
		return "", "", errors.New("cannot update a detached HEAD; reinstall with a branch ref")
	}

	wt, err := repo.Worktree()
	if err != nil {
		return "", "", fmt.Errorf("getting worktree: %w", err)
	}

	methods := authChain(repoURL)

	var lastErr error

	for _, m := range methods {
		auth, aErr := m.fn(repoURL)
		if aErr != nil {
			lastErr = fmt.Errorf("%s: %w", m.name, aErr)

			continue
		}

		pErr := wt.Pull(&git.PullOptions{
			Auth:          auth,
			RemoteName:    "origin",
			ReferenceName: head.Name(),
			SingleBranch:  true,
		})

		if errors.Is(pErr, git.NoErrAlreadyUpToDate) {
			newHead, err := repo.Head()
			if err != nil {
				return "", "", fmt.Errorf("head after pull: %w", err)
			}

			return oldCommit, newHead.Hash().String(), nil
		}

		if pErr != nil {
			if !errors.Is(pErr, transport.ErrAuthenticationRequired) && !errors.Is(pErr, transport.ErrAuthorizationFailed) {
				return "", "", fmt.Errorf("pull: %w", pErr)
			}

			lastErr = fmt.Errorf("%s: %w", m.name, pErr)

			continue
		}

		newHead, err := repo.Head()
		if err != nil {
			return "", "", fmt.Errorf("head after pull: %w", err)
		}

		return oldCommit, newHead.Hash().String(), nil
	}

	return "", "", fmt.Errorf("pull: auth exhausted: %w", lastErr)
}

// HeadCommit returns the current HEAD commit hash of a git repo directory.
func HeadCommit(dir string) (string, error) {
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return "", err
	}

	head, err := repo.Head()
	if err != nil {
		return "", err
	}

	return head.Hash().String(), nil
}
