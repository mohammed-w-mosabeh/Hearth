package safeexec

import (
	"errors"
	"slices"
	"testing"
)

func TestGitArguments(t *testing.T) {
	good := map[string][]string{
		"git-tracked": GitTracked("/home/u/app", "a b/-x"),
		"git-commit":  GitCommit("/home/u/app", ""),
		"git-staged":  GitStaged("/home/u/app", ""),
		"git-index":   GitIndex("/home/u/app", ""),
		"git-new":     GitNew("/home/u/app", ""),
	}
	for name, args := range good {
		if err := allowlist[name].Validate(args); err != nil {
			t.Errorf("%s %q: %v", name, args, err)
		}
		// Each takes its own list only, whole and in order.
		for other := range good {
			if other != name && allowlist[other].Validate(args) == nil {
				t.Errorf("%s takes the arguments of %s", other, name)
			}
		}
		for i := range args {
			if allowlist[name].Validate(slices.Delete(slices.Clone(args), i, i+1)) == nil {
				t.Errorf("%s without %q is taken", name, args[i])
			}
			if allowlist[name].Validate(slices.Insert(slices.Clone(args), i, "--exec-path=/tmp")) == nil {
				t.Errorf("%s with an option at %d is taken", name, i)
			}
		}
	}
	for _, args := range [][]string{
		nil, {"status"}, GitTracked("app", "x"), GitTracked("/a/../b", "x"), GitTracked("/a", "/etc"), GitTracked("/a", ".."),
		GitTracked("/a", "../b"), GitTracked("/a", "."), GitTracked("/a", "b/../c"), GitTracked("/a", ""), GitTracked("", "x"),
	} {
		if err := allowlist["git-tracked"].Validate(args); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("git-tracked %q: %v", args, err)
		}
	}
}
