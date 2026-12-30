package points

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// maxHook bounds what apt writes to its hook.
const maxHook = 16 << 20

// parseHook reads what apt tells a DPkg::Pre-Install-Pkgs hook of version 3:
// its settings, an empty line, then one line for each package,
// "name old arch multiarch < new arch multiarch file". It returns the
// packages that are installed now and about to change.
func parseHook(text string) ([]string, error) {
	head, body, ok := strings.Cut(text, "\n\n")
	if !ok || !strings.HasPrefix(head, "VERSION 3\n") {
		return nil, errors.New("not apt's hook protocol")
	}
	out := []string{}
	for l := range strings.SplitSeq(body, "\n") {
		f := strings.SplitN(l, " ", 9)
		if len(f) != 9 || f[1] == "-" || f[8] == "**CONFIGURE**" {
			continue
		}
		if id := f[0] + ":" + f[2]; safeexec.DebPackageArch(id) == nil && !slices.Contains(out, id) && len(out) < 10000 {
			out = append(out, id)
		}
	}
	return out, nil
}

// RunHook is what apt's hook starts. It uses only what is on the disk, and it
// may fail: the script around it always lets apt go on.
func (m *Maker) RunHook(ctx context.Context, in io.Reader) error {
	if _, err := os.Lstat(filepath.Join(m.Store.Dir, hookFlag)); err != nil {
		return nil // the user has not agreed to it
	}
	ctx, cancel := context.WithTimeout(ctx, hookTime)
	defer cancel()
	b, err := io.ReadAll(io.LimitReader(in, maxHook))
	if err != nil {
		return err
	}
	names, err := parseHook(string(b))
	if err != nil || len(names) == 0 {
		return err
	}
	if m.made(names) {
		return nil
	}
	_, err = m.Make(ctx, Request{Trigger: ByHook, Packages: names, Download: No})
	return err
}

// made reports whether Hearth has just made a point for this very update.
func (m *Maker) made(names []string) bool {
	b, err := readFile(filepath.Join(m.Store.Dir, openFile))
	if err != nil {
		return false
	}
	p, err := m.Store.Point(strings.TrimSpace(string(b)))
	if err != nil || m.Store.Now().Sub(time.UnixMilli(p.Time)) > 3*time.Hour {
		return false
	}
	old, err := m.Store.Packages(p.ID)
	if err != nil {
		return false
	}
	now, _, err := installed(m.Root)
	if err != nil || !slices.EqualFunc(old, now, func(a, b Package) bool { return a.ID() == b.ID() && a.Version == b.Version }) {
		return false
	}
	for _, n := range names {
		if !slices.ContainsFunc(p.Changes, func(c Change) bool { return c.ID() == n && c.File != nil }) {
			return false
		}
	}
	return true
}
