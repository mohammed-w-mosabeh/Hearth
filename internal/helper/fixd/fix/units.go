package fix

import (
	"bufio"
	"context"
	"errors"
	"io"
	"iter"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// Units is System on the running machine. It starts the fixed units with
// systemctl, which as root talks to systemd directly: undoing a fix must
// work from a rescue shell, without the message bus.
type Units struct{}

func lines(r io.Reader) iter.Seq[string] {
	return func(yield func(string) bool) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			if !yield(sc.Text()) {
				return
			}
		}
	}
}

// Start implements System.
func (Units) Start(ctx context.Context, unit string) error {
	args := []string{"start", unit}
	if unit == daemonReload {
		args = []string{daemonReload}
	}
	_, err := safeexec.Run(ctx, "hearth-fix-unit", args...) // the exit code is in err
	return err
}

// Settle implements System.
func (Units) Settle(ctx context.Context) error {
	for {
		res, err := safeexec.Run(ctx, "hearth-fix-unit", safeexec.FixUnitStates()...)
		if err != nil {
			return err
		}
		if !strings.Contains(string(res.Stdout), "activating") { // or deactivating
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Candidate implements System with apt-cache policy.
func (Units) Candidate(ctx context.Context, pkg string) (string, error) {
	res, err := safeexec.Run(ctx, "apt-cache-policy", safeexec.AptPolicy(pkg)...)
	if err != nil {
		return "", err
	}
	sources, err := safeexec.Run(ctx, "apt-cache-policy", safeexec.AptPolicy("")...)
	if err != nil {
		return "", err
	}
	return origin(string(res.Stdout), string(sources.Stdout)), nil
}

var (
	policySource  = lazyre.New(`^ +-?[0-9]+ (\S+ \S+ \S+ Packages)$`)
	policyRelease = lazyre.New(`(?:^|,)o=([^,]*)`)
)

// origin finds the source of the candidate version in "apt-cache policy
// PKG", and that source's origin in "apt-cache policy". A version two
// origins offer counts as foreign: apt picks either.
func origin(pkg, sources string) string {
	origins, src := map[string]string{}, ""
	for l := range strings.Lines(sources) {
		l = strings.TrimRight(l, "\n")
		if m := policySource.FindStringSubmatch(l); m != nil {
			src = m[1]
		} else if rel, ok := strings.CutPrefix(strings.TrimSpace(l), "release "); ok && src != "" {
			if m := policyRelease.FindStringSubmatch(rel); m != nil {
				origins[src] = m[1]
			}
			src = ""
		}
	}
	candidate, in, found := "", false, ""
	for l := range strings.Lines(pkg) {
		l = strings.TrimRight(l, "\n")
		if v, ok := strings.CutPrefix(l, "  Candidate: "); ok {
			candidate = v
			continue
		}
		if len(l) > 5 && (strings.HasPrefix(l, "     ") || strings.HasPrefix(l, " *** ")) && l[5] != ' ' {
			in = strings.Fields(l[5:])[0] == candidate
			continue
		}
		if m := policySource.FindStringSubmatch(l); m != nil && in {
			o := origins[m[1]]
			if o == "" {
				o = "unknown"
			}
			if found != "" && found != o {
				return "several"
			}
			found = o
		}
	}
	if candidate == "" || candidate == "(none)" {
		return ""
	}
	if found == "" {
		return "unknown"
	}
	return found
}

var simulated = lazyre.New(`^(Inst|Remv|Purg) ([a-z0-9][a-z0-9+.-]*)(?::[a-z0-9]+)? `)

// Simulate implements System with apt-get -s.
func (Units) Simulate(ctx context.Context, verb string, pkgs ...string) (install, remove []string, err error) {
	res, err := safeexec.Run(ctx, "apt-get-dry-run", safeexec.AptDryRun(verb, pkgs)...)
	if err != nil {
		return nil, nil, err
	}
	if res.Truncated {
		return nil, nil, errors.New("fix: apt said too much")
	}
	install, remove = parseSimulation(string(res.Stdout))
	return install, remove, nil
}

func parseSimulation(out string) (install, remove []string) {
	for l := range strings.Lines(out) {
		if m := simulated.FindStringSubmatch(l); m != nil {
			if m[1] == "Inst" {
				install = append(install, m[2])
			} else {
				remove = append(remove, m[2])
			}
		}
	}
	return install, remove
}
