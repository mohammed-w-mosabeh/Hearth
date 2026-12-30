package updates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/updwhy"
)

var errUnknown = errors.New("not among the updates")

// News is what a newer version brings.
type News struct {
	Name     string         `json:"name"`
	Version  string         `json:"version"`
	Entries  []updwhy.Entry `json:"entries"`
	News     []updwhy.Entry `json:"news"` // NEWS.Debian: what to know beforehand
	More     bool           `json:"more"`
	From     string         `json:"from"`              // "source", "package", or "" when there is none
	Skipped  string         `json:"skipped,omitempty"` // offline or metered: nothing was fetched
	Homepage string         `json:"homepage,omitempty"`
	Size     int64          `json:"size"` // of the package, should it be asked for
}

const (
	maxNews = 300
	newsFor = 3 * time.Minute
)

type newsRequest struct {
	Name   string `json:"name"`
	Arch   string `json:"arch"`
	Anyway bool   `json:"anyway"`
	// Package reads the texts in the package itself, which fetches it.
	Package bool `json:"package"`
}

func (s *Service) handleNews(w http.ResponseWriter, r *http.Request) {
	var q newsRequest
	if !decode(w, r, &q) {
		return
	}
	n, err := s.News(r.Context(), q)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, n)
}

// News reads the changelog of a waiting update. The version always comes
// from the last look, never from the page.
func (s *Service) News(ctx context.Context, q newsRequest) (*News, error) {
	s.mu.Lock()
	last := s.last
	s.mu.Unlock()
	if last == nil {
		return nil, errUnknown
	}
	out := &News{Name: q.Name, Entries: []updwhy.Entry{}, News: []updwhy.Entry{}}
	since := ""
	if i := slices.IndexFunc(last.Updates, func(u updwhy.Update) bool { return u.Name == q.Name && u.Arch == q.Arch }); i >= 0 {
		u := last.Updates[i]
		out.Version, since, out.Homepage, out.Size = u.New, u.SourceOld, u.Homepage, u.Size
	} else if i := slices.IndexFunc(last.Reasons, func(r updwhy.Reason) bool { return r.Name == q.Name && r.Arch == q.Arch && r.Newest != "" }); i >= 0 {
		r := last.Reasons[i]
		out.Version, since, out.Size = r.Newest, r.SourceOld, -1
	} else {
		return nil, errUnknown
	}
	spec := q.Name + ":" + q.Arch + "=" + out.Version
	if q.Arch == "all" {
		spec = q.Name + "=" + out.Version
	}
	if name, _, _ := strings.Cut(spec, "="); safeexec.DebPackageArch(name) != nil || safeexec.DebVersion(out.Version) != nil {
		return nil, errUnknown
	}
	s.news.Lock()
	defer s.news.Unlock()
	sum := sha256.Sum256([]byte(spec + " " + since))
	cache := filepath.Join(s.cfg.Dir, "news", hex.EncodeToString(sum[:])+".json")
	var kept News
	if readJSON(cache, &kept) == nil && (!q.Package || kept.From == "package") {
		return &kept, nil
	}
	if s.may(ctx, q.Anyway) != nil {
		out.Skipped = "metered"
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, newsFor)
	defer cancel()
	if err := os.MkdirAll(filepath.Join(s.cfg.Dir, "news"), 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(s.cfg.Dir, "news-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if q.Package {
		err = s.fromPackage(ctx, dir, spec, since, out)
	} else {
		err = s.fromSource(ctx, dir, spec, since, out)
	}
	if err != nil {
		return nil, err
	}
	if out.Skipped == "" {
		s.keep(cache, out)
	}
	return out, nil
}

func (s *Service) apt(ctx context.Context, dir string, args ...string) (string, error) {
	// TMPDIR: apt renames the changelog from there into dir, which fails when
	// /tmp is a file system of its own, as it is on Debian 13.
	return s.cfg.Run(ctx, pkgs.Job{Desc: "Read what an update brings", Path: "/usr/bin/apt-get", Argv: append([]string{"apt-get", "-q"}, args...),
		Env: []string{"LC_ALL=C", "LANGUAGE=C", "TMPDIR=" + dir}, Dir: dir, Background: true, MaxMemory: 300 << 20, Stop: true})
}

// offline tells a network that is down from a source without the text.
func offline(text string) bool {
	return slices.ContainsFunc([]string{"Could not resolve", "Temporary failure", "Could not connect", "Unable to connect", "timed out", "unreachable", "Cannot initiate"},
		func(w string) bool { return strings.Contains(text, w) })
}

func (s *Service) fromSource(ctx context.Context, dir, spec, since string, out *News) error {
	text, err := s.apt(ctx, dir, "-d", "changelog", spec)
	b, rerr := os.ReadFile(filepath.Join(dir, out.Name+".changelog")) // #nosec G304 -- a folder of our own, a checked name
	if err != nil || rerr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && offline(text+err.Error()) {
			out.Skipped = "offline"
		}
		if err != nil {
			s.cfg.Log.Info("updates: no changelog from the source", "package", out.Name, "said", text[max(0, len(text)-500):])
		}
		return nil // the source has none
	}
	out.From = "source"
	out.Entries, out.More = updwhy.ParseChangelog(strings.ToValidUTF8(string(b[:min(len(b), updwhy.MaxChangelog)]), "�"), since)
	return nil
}

func (s *Service) fromPackage(ctx context.Context, dir, spec, since string, out *News) error {
	deb := ""
	name, version, _ := strings.Cut(spec, "=")
	base, _, _ := strings.Cut(name, ":")
	want := base + "_" + strings.ReplaceAll(version, ":", "%3a") + "_*.deb"
	if l, _ := filepath.Glob(filepath.Join(s.cfg.Archive, want)); len(l) == 1 {
		deb = l[0]
	} else {
		if text, err := s.apt(ctx, dir, "download", spec); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if offline(text + err.Error()) {
				out.Skipped = "offline"
			}
			return nil
		}
		l, _ := filepath.Glob(filepath.Join(dir, "*.deb"))
		if len(l) != 1 {
			return nil
		}
		deb = l[0]
	}
	if _, err := s.cfg.Run(ctx, pkgs.Job{Desc: "Read the notes in a package", Path: s.cfg.Exe, Argv: []string{"hearthd", "updates-notes", deb, base}, Dir: dir,
		Background: true, MaxMemory: 200 << 20, Stop: true}); err != nil {
		return err
	}
	var n updwhy.Notes
	if err := readJSON(filepath.Join(dir, updwhy.NotesFile), &n); err != nil {
		return err
	}
	out.From = "package"
	out.Entries, out.More = updwhy.ParseChangelog(n.Changelog, since)
	out.News, _ = updwhy.ParseChangelog(n.News, since)
	return nil
}

// keep stores an answer, and drops the oldest beyond the limit.
func (s *Service) keep(name string, n *News) {
	b, err := json.Marshal(n)
	if err != nil || os.WriteFile(name, b, 0o600) != nil {
		return
	}
	files, err := os.ReadDir(filepath.Dir(name))
	if err != nil || len(files) <= maxNews {
		return
	}
	at := map[string]time.Time{}
	for _, f := range files {
		if fi, err := f.Info(); err == nil {
			at[f.Name()] = fi.ModTime()
		}
	}
	slices.SortFunc(files, func(a, b os.DirEntry) int { return at[a.Name()].Compare(at[b.Name()]) })
	for _, f := range files[:len(files)-maxNews] {
		_ = os.Remove(filepath.Join(filepath.Dir(name), f.Name()))
	}
}
