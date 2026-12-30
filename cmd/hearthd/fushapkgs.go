package main

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/mohammed-w-mosabeh/hearth/internal/discovery"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha"
	"github.com/mohammed-w-mosabeh/hearth/internal/kernels"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/uninstall"
)

// fushaPackages are the packages the uninstall page can free space with:
// old kernels, what was installed for something that is gone, and settings
// left by removed packages.
func fushaPackages(ctx context.Context, installed func() ([]discovery.Package, error), log *slog.Logger) []fusha.Package {
	pkgs, err := installed()
	if err != nil {
		log.Warn("fusha: dpkg's packages", "err", err)
		return nil
	}
	size := map[string]int64{}
	var out, configs []fusha.Package
	for _, p := range pkgs {
		size[p.ID()] = p.InstalledKiB << 10
		if p.State == "config-files" {
			configs = append(configs, fusha.Package{ID: p.ID(), Kind: "config"})
		}
	}
	running := osRelease()
	seen := map[string]bool{}
	for _, k := range kernels.Old(pkgs, running) {
		seen[k.Package] = true
		out = append(out, fusha.Package{ID: k.Package, Kind: "kernel", Bytes: k.Size})
	}
	guard := uninstall.Guard{Installed: pkgs, Running: running}
	res, err := safeexec.Run(ctx, "apt-get-simulate", safeexec.AptSimulate()...)
	if err == nil && res.ExitCode == 0 {
		gone, perr := uninstall.Removals(string(res.Stdout), pkgs)
		if perr != nil {
			log.Warn("fusha: apt's simulation", "err", perr)
		}
		for _, id := range gone {
			if !seen[id] && guard.Blocked(id) == "" {
				out = append(out, fusha.Package{ID: id, Kind: "auto", Bytes: size[id]})
			}
		}
	} else {
		log.Warn("fusha: apt could not simulate", "err", err, "exit", res.ExitCode)
	}
	return append(out, configs...)
}

// resolved is path without links, so that paths compare exactly.
func resolved(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return filepath.Clean(path)
}
