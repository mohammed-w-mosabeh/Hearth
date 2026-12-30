package pkgs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/discovery"
	"github.com/mohammed-w-mosabeh/hearth/internal/unattended"
)

// Removal of packages from managers other than dpkg (ROADMAP 3.2). Each
// remove is previewed (the item, or why it is blocked) and confirmed with
// the token. Snaps go through snapd, which asks polkit; the others run
// the manager's own uninstall (or gio trash for a Go binary) through
// UserRunner. pip --user packages are listed only.

// ExtraConfig configures the extra managers' actions.
type ExtraConfig struct {
	Find discovery.ExtraConfig
	Run  *UserRunner
	// SnapPoll is how often a snap removal is checked; default 1 s.
	SnapPoll time.Duration
}

type extraKind struct {
	kind  string
	list  func(ctx context.Context, c discovery.ExtraConfig) discovery.ExtraList
	valid func(target string) error
}

var extraKinds = []extraKind{
	{"flatpak", func(_ context.Context, c discovery.ExtraConfig) discovery.ExtraList { return discovery.Flatpak(c) }, validFlatpak},
	{"snap", discovery.Snap, matches(discovery.SnapNameRe, "a snap name")},
	{"npm", func(_ context.Context, c discovery.ExtraConfig) discovery.ExtraList { return discovery.Npm(c) }, validNpm},
	{"cargo", func(_ context.Context, c discovery.ExtraConfig) discovery.ExtraList { return discovery.Cargo(c) },
		matches(discovery.CrateNameRe, "a crate name")},
	{"gobin", func(_ context.Context, c discovery.ExtraConfig) discovery.ExtraList { return discovery.GoBinaries(c) },
		matches(discovery.GoBinNameRe, "a program name")},
}

func matches(re interface{ MatchString(string) bool }, what string) func(string) error {
	return func(s string) error {
		if !re.MatchString(s) {
			return fmt.Errorf("target must be %s", what)
		}
		return nil
	}
}

// validFlatpak checks "<system|user>/<app|runtime>/<id>/<arch>/<branch>".
func validFlatpak(s string) error {
	f := strings.Split(s, "/")
	if len(f) != 5 || (f[0] != "system" && f[0] != "user") || (f[1] != "app" && f[1] != "runtime") {
		return errors.New(`target must be "<system|user>/<app|runtime>/<id>/<arch>/<branch>"`)
	}
	for _, p := range f[2:] {
		if !discovery.FlatpakRefRe.MatchString(p) {
			return errors.New("bad flatpak ref")
		}
	}
	return nil
}

// validNpm checks "<prefix>::<name>".
func validNpm(s string) error {
	prefix, name, ok := strings.Cut(s, "::")
	if !ok || !filepath.IsAbs(prefix) || filepath.Clean(prefix) != prefix || !discovery.NpmNameRe.MatchString(name) {
		return errors.New(`target must be "<prefix>::<package>"`)
	}
	return nil
}

// RegisterExtra adds <kind>/remove for flatpak, snap, npm, cargo and gobin.
func RegisterExtra(reg *actions.Registry, cfg ExtraConfig) {
	for _, k := range extraKinds {
		reg.Register(actions.Action{Kind: k.kind, Name: "remove", Risk: actions.Destructive,
			Validate: func(r actions.Request) error {
				if len(r.Params) != 0 {
					return errors.New("params must be empty")
				}
				return k.valid(r.Target)
			},
			Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
				return extraPlan(ctx, cfg, k, r.Target)
			},
			Run: func(ctx context.Context, _ actions.Request, p actions.Plan) (actions.Result, error) {
				return extraRun(ctx, cfg, k.kind, p)
			}})
	}
}

// RemoveExtra removes the package id of manager kind exactly as kind/remove
// does, from a fresh listing: refused unless it is listed and removable
// now (Uninstall completely, SECURITY S16a, S16k).
func RemoveExtra(ctx context.Context, cfg ExtraConfig, kind, id string) error {
	if unattended.Is(ctx) && kind == "flatpak" && strings.HasPrefix(id, "system/") {
		return unattended.ErrWouldPrompt // the system installation's helper asks polkit (S15d)
	}
	for _, k := range extraKinds {
		if k.kind != kind {
			continue
		}
		if err := k.valid(id); err != nil {
			return err
		}
		p, err := extraPlan(ctx, cfg, k, id)
		if err != nil {
			return err
		}
		if len(p.Blocked) > 0 {
			return fmt.Errorf("%s cannot be removed (%s)", id, p.Blocked[0].Reason)
		}
		res, err := extraRun(ctx, cfg, kind, p)
		if err != nil {
			return err
		}
		if len(res.Failed) > 0 {
			return errors.New(res.Failed[0].Detail)
		}
		return nil
	}
	return fmt.Errorf("no package manager %q", kind)
}

func extraPlan(ctx context.Context, cfg ExtraConfig, k extraKind, target string) (actions.Plan, error) {
	l := k.list(ctx, cfg.Find)
	p := actions.Plan{Summary: "remove " + target, Items: []actions.Item{}, Blocked: []actions.Blocked{}}
	for _, x := range l.Packages {
		if x.ID != target {
			continue
		}
		p.Summary = "remove " + x.Name
		it := actions.Item{ID: x.ID, Name: x.Name, Detail: x.Version}
		if !x.Removable {
			if len(x.UsedBy) > 0 {
				it.Detail = strings.Join(x.UsedBy, ", ")
			}
			p.Blocked = append(p.Blocked, actions.Blocked{Item: it, Reason: x.Why})
			return p, nil
		}
		p.Items = append(p.Items, it)
		p.State = x // what was shown is what is removed
		return p, nil
	}
	if !l.Available {
		return p, actions.Errorf(http.StatusServiceUnavailable, "%s is not installed", l.Manager)
	}
	return p, actions.Errorf(http.StatusNotFound, "%s is not installed", target)
}

func extraRun(ctx context.Context, cfg ExtraConfig, kind string, p actions.Plan) (actions.Result, error) {
	res := actions.Result{Failed: []actions.Blocked{}}
	x, ok := p.State.(discovery.ExtraPackage)
	if !ok || len(p.Items) == 0 {
		return res, nil
	}
	// As with apt: the removal goes on if the browser goes away.
	ctx = context.WithoutCancel(ctx)
	var err error
	switch kind {
	case "snap":
		err = removeSnap(ctx, cfg, x.Name, "")
	default:
		path, argv, env := command(cfg.Find, kind, x)
		_, err = cfg.Run.Run(ctx, "Remove "+x.Name, path, argv, env)
	}
	if err != nil {
		it := p.Items[0]
		it.Detail = err.Error()
		reason := ReasonError
		if d := strings.ToLower(it.Detail); strings.Contains(d, "not authorized") || strings.Contains(d, "not allowed for user") || strings.Contains(d, "access denied") {
			reason = ReasonUnauthorized
		}
		res.Failed = append(res.Failed, actions.Blocked{Item: it, Reason: reason})
		return res, nil
	}
	res.Done = 1
	return res, nil
}

// command is the fixed uninstall command for x; arguments come from the
// listing, which validated them.
func command(c discovery.ExtraConfig, kind string, x discovery.ExtraPackage) (path string, argv, env []string) {
	basePath := "/usr/local/bin:/usr/bin:/bin"
	home := "HOME=" + c.Home
	switch kind {
	case "flatpak":
		f := strings.Split(x.ID, "/") // installation/kind/id/arch/branch
		return "/usr/bin/flatpak", []string{"flatpak", "uninstall", "-y", "--" + f[0], strings.Join(f[1:], "/")},
			[]string{home, "PATH=" + basePath}
	case "npm":
		prefix := x.Location
		bin := filepath.Join(prefix, "bin")
		// npm is "#!/usr/bin/env node": its own node must come first.
		return filepath.Join(bin, "npm"), []string{"npm", "uninstall", "--global", x.Name},
			[]string{home, "PATH=" + bin + ":" + basePath, "NPM_CONFIG_PREFIX=" + prefix}
	case "cargo":
		bin := filepath.Join(x.Location, "bin")
		return filepath.Join(bin, "cargo"), []string{"cargo", "uninstall", x.Name},
			[]string{home, "PATH=" + bin + ":" + basePath, "CARGO_HOME=" + x.Location}
	case "gobin":
		// Into the trash, not deleted (SECURITY S17).
		return "/usr/bin/gio", []string{"gio", "trash", "--", x.Location}, []string{home, "PATH=" + basePath}
	}
	return "", nil, nil
}

// UpdateFlatpaks updates the user's and the system's Flatpak apps, as the
// user (Hissa's waiting list, S26). Without Flatpak there is nothing to do.
func UpdateFlatpaks(ctx context.Context, run *UserRunner, home string) error {
	const bin = "/usr/bin/flatpak"
	if _, err := os.Stat(bin); err != nil {
		return nil //nolint:nilerr // not installed
	}
	_, err := run.Run(ctx, "Update Flatpak apps", bin, []string{"flatpak", "update", "-y", "--noninteractive"},
		[]string{"HOME=" + home, "PATH=/usr/local/bin:/usr/bin:/bin"})
	return err
}

// ListUnused lists what Flatpak and snapd keep and nothing needs.
func ListUnused(ctx context.Context, cfg ExtraConfig) []discovery.Unused {
	return append(discovery.FlatpakUnused(ctx, cfg.Find), discovery.SnapUnused(ctx, cfg.Find)...)
}

// RemoveUnused removes one of them by its manager, if it is still listed.
func RemoveUnused(ctx context.Context, cfg ExtraConfig, u discovery.Unused) error {
	if !slices.ContainsFunc(ListUnused(ctx, cfg), func(x discovery.Unused) bool {
		return x.Manager == u.Manager && x.ID == u.ID && x.Revision == u.Revision
	}) {
		return ErrNeeded
	}
	if u.Manager == "snap" {
		return removeSnap(ctx, cfg, u.ID, u.Revision)
	}
	return RemoveExtra(ctx, cfg, "flatpak", u.ID)
}

// ErrNeeded is for something that is in use again, or gone.
var ErrNeeded = errors.New("it is needed again, or gone")

// removeSnap asks snapd to remove name, or only a revision of it (snapd asks
// polkit, interactively), and follows the change to its end.
func removeSnap(ctx context.Context, cfg ExtraConfig, name, revision string) error {
	ask := map[string]string{"action": "remove"}
	if revision != "" {
		ask["revision"] = revision
	}
	body, err := json.Marshal(ask)
	if err != nil {
		return err
	}
	var r struct {
		Change string `json:"change"`
	}
	if unattended.Is(ctx) {
		return unattended.ErrWouldPrompt // snapd asks polkit to remove a snap (S15d)
	}
	if err := discovery.SnapdJSON(ctx, cfg.Find.SnapSocket, http.MethodPost, "/v2/snaps/"+name,
		bytes.NewReader(body), &r, "X-Allow-Interaction", "true"); err != nil {
		return err
	}
	if r.Change == "" || strings.ContainsAny(r.Change, "/?#") {
		return errors.New("snapd did not start a change")
	}
	poll := cfg.SnapPoll
	if poll == 0 {
		poll = time.Second
	}
	deadline := time.Now().Add(30 * time.Minute)
	for time.Now().Before(deadline) {
		var c struct {
			Result struct {
				Ready  bool   `json:"ready"`
				Status string `json:"status"`
				Err    string `json:"err"`
			} `json:"result"`
		}
		if err := discovery.SnapdJSON(ctx, cfg.Find.SnapSocket, http.MethodGet, "/v2/changes/"+r.Change, nil, &c); err != nil {
			return err
		}
		if c.Result.Ready {
			if c.Result.Status != "Done" {
				return errors.New(c.Result.Err)
			}
			return nil
		}
		time.Sleep(poll)
	}
	return errors.New("snapd did not finish in 30 minutes")
}
