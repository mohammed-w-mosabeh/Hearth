package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
)

// space is what Hearth's Disk space page opens with. A read-only token can
// ask for no more than that.
func space(ctx context.Context, c *client, asJSON bool, w io.Writer) error {
	body, err := c.get(ctx, "/api/v1/fusha/summary")
	if err != nil {
		return err
	}
	if asJSON {
		return raw(w, body)
	}
	var s struct {
		Mounts []struct {
			Path    string           `json:"path"`
			Size    int64            `json:"size"`
			Used    int64            `json:"used"`
			Free    int64            `json:"free"`
			Reclaim map[string]int64 `json:"reclaim"`
		} `json:"mounts"`
		User *struct {
			Finished string `json:"finished"`
		} `json:"user"`
		Held struct {
			Count int64 `json:"count"`
			Bytes int64 `json:"bytes"`
		} `json:"held"`
	}
	if err := json.Unmarshal(body, &s); err != nil {
		return fmt.Errorf("unexpected answer: %w", err)
	}
	rows := make([][]string, 0, len(s.Mounts))
	for _, m := range s.Mounts {
		rows = append(rows, []string{m.Path, amount(m.Size), amount(m.Used), amount(m.Free), amount(m.Reclaim["rebuild"]), amount(m.Reclaim["redownload"]), amount(m.Reclaim["restorable"]), amount(m.Reclaim["permanent"])})
	}
	if err := table(w, []string{"MOUNT", "SIZE", "USED", "FREE", "REBUILDS", "DOWNLOADS AGAIN", "RESTORABLE", "GONE FOR GOOD"}, rows); err != nil {
		return err
	}
	last := "never: scan on Hearth's Disk space page"
	if s.User != nil {
		last = clean(s.User.Finished)
	}
	_, err = fmt.Fprintf(w, "\nLast scan  %s\nHeld       %d items, %s\n", last, s.Held.Count, amount(s.Held.Bytes))
	return err
}

func amount(n int64) string {
	if n <= 0 {
		return "0"
	}
	return size(float64(n))
}

// maxFolders is how many folders a scan prints.
const maxFolders = 20

type folder struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Files int64  `json:"files"`
}

type report struct {
	Root string `json:"root"`
	scan.Totals
	// Leftovers is what build tools made and can make again.
	Leftovers int64    `json:"leftovers"`
	Folders   []folder `json:"folders"`
}

// spaceScan measures a folder of the user's, here and now: it needs neither
// hearthd nor a token, only reads, and nothing is kept.
func spaceScan(ctx context.Context, root, home string, asJSON bool, w io.Writer) error {
	root, err := scanRoot(root, home)
	if err != nil {
		return err
	}
	mounts, err := scan.Mounts("/proc/self/mountinfo", root)
	if err != nil {
		return err
	}
	snap, err := scan.Run(ctx, scan.Options{Root: root, Home: home, Mounts: mounts, Kinds: scan.Kinds(home)})
	if err != nil {
		return err
	}
	out := report{Root: root, Totals: snap.Totals, Folders: []folder{}}
	for _, u := range snap.Units {
		if u.Rule != "" {
			out.Leftovers += max(0, u.Bytes-u.Shared)
		}
	}
	for _, n := range snap.Nodes {
		if n.Parent == 0 {
			out.Folders = append(out.Folders, folder{n.Name, n.Bytes, n.Files})
		}
	}
	slices.SortStableFunc(out.Folders, func(a, b folder) int { return cmp.Compare(b.Bytes, a.Bytes) })
	out.Folders = out.Folders[:min(len(out.Folders), maxFolders)]
	if asJSON {
		b, err := json.Marshal(out)
		if err != nil {
			return err
		}
		return raw(w, b)
	}
	rows := make([][]string, 0, len(out.Folders))
	for _, f := range out.Folders {
		rows = append(rows, []string{amount(f.Bytes), strconv.FormatInt(f.Files, 10), f.Name})
	}
	if err := table(w, []string{"SIZE", "FILES", "NAME"}, rows); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "\n%s  %s in %d files\nBuild output that can be made again  %s\n", clean(root), amount(out.Bytes), out.Files, amount(out.Leftovers))
	if err == nil && out.Errors > 0 {
		_, err = fmt.Fprintf(w, "Folders that could not be read  %d\n", out.Errors)
	}
	return err
}

// scanRoot is the folder to scan: the home, or one inside it, as hearthd
// also has it.
func scanRoot(root, home string) (string, error) {
	home, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(home) {
		return "", errors.New("$HOME is not a folder")
	}
	if root == "" {
		return home, nil
	}
	if root, err = filepath.Abs(root); err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		return "", errors.New("--root is not a folder")
	}
	if rel, err := filepath.Rel(home, root); err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("--root must be in your home folder")
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return "", errors.New("--root is not a folder")
	}
	return root, nil
}
