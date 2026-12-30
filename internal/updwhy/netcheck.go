package updwhy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/debver"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// aptConf makes apt fetch into dir and run no command of anyone's. It is
// read after the system's own settings, so a proxy that is set there works.
func aptConf(dir string, lists bool, sources string) string {
	var b strings.Builder
	for _, k := range []string{"APT::Update::Pre-Invoke", "APT::Update::Post-Invoke", "APT::Update::Post-Invoke-Success", "DPkg::Pre-Invoke", "DPkg::Post-Invoke", "DPkg::Pre-Install-Pkgs"} {
		fmt.Fprintf(&b, "#clear %s;\n", k)
	}
	set := func(k, v string) { fmt.Fprintf(&b, "%s \"%s\";\n", k, v) }
	set("Dir::State::lists", dir+"/lists/")
	set("Dir::Cache", dir+"/")
	set("Dir::Cache::pkgcache", "")
	set("Dir::Cache::srcpkgcache", "")
	set("Debug::NoLocking", "true")
	set("Acquire::Languages", "none")
	set("Acquire::Retries", "0")
	set("Acquire::http::Timeout", "10")
	set("Acquire::https::Timeout", "10")
	for _, t := range []string{"Translations", "Contents-deb", "Contents-udeb", "DEP-11", "DEP-11-icons-small", "DEP-11-icons", "DEP-11-icons-hidpi", "DEP-11-icons-large", "CNF"} {
		set("Acquire::IndexTargets::deb::"+t+"::DefaultEnabled", "false")
	}
	if !lists {
		set("Acquire::IndexTargets::deb::Packages::DefaultEnabled", "false")
	}
	if sources != "" {
		set("Dir::Etc::sourcelist", sources)
		set("Dir::Etc::sourceparts", "/dev/null")
	}
	return b.String()
}

// disabledList writes the sources that are switched off as if they were on.
func disabledList(list []Source) string {
	var b strings.Builder
	for _, s := range list {
		if s.Enabled || !strings.HasPrefix(s.raw, "http://") && !strings.HasPrefix(s.raw, "https://") {
			continue
		}
		fmt.Fprintf(&b, "Types: deb\nURIs: %s\nSuites: %s\n", s.raw, s.Suite)
		if len(s.Components) > 0 {
			fmt.Fprintf(&b, "Components: %s\n", strings.Join(s.Components, " "))
		}
		if s.arch != "" {
			fmt.Fprintf(&b, "Architectures: %s\n", strings.Join(strings.FieldsFunc(s.arch, func(r rune) bool { return r == ',' || r == ' ' }), " "))
		}
		if s.key != "" {
			fmt.Fprintf(&b, "Signed-By: %s\n", strings.ReplaceAll(s.key, "\n", "\n "))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Check asks every source for its signed list of contents, in a folder of
// the user's own. With disabled, it also reads the package lists of sources
// that are switched off, to see whether one of them has something newer.
func (w *Worker) Check(ctx context.Context, disabled bool) error {
	if !filepath.IsAbs(w.Dir) || strings.ContainsAny(w.Dir, "\"\\\n;") {
		return errors.New("the folder has a name apt's settings cannot hold")
	}
	f, err := w.base()
	if err != nil {
		return err
	}
	conf := filepath.Join(w.Dir, safeexec.AptConf)
	fetch := func(lists bool, sources string) (string, error) {
		for _, d := range []string{"lists/partial", "archives/partial"} {
			if err := os.MkdirAll(filepath.Join(w.Dir, d), 0o700); err != nil {
				return "", err
			}
		}
		if err := os.WriteFile(conf, []byte(aptConf(w.Dir, lists, sources)), 0o600); err != nil {
			return "", err
		}
		res, err := w.Run(ctx, "apt-get-check", safeexec.AptCheck(conf)...)
		text := string(res.Stdout) + "\n" + string(res.Stderr)
		if err != nil && res.ExitCode == 0 {
			return "", err
		}
		return text, nil
	}
	defer func() { _ = os.Remove(conf) }()
	text, err := fetch(false, "")
	if err != nil {
		return err
	}
	problems, answered := parseCheck(text)
	if !answered {
		return errAnswer
	}
	out := Check{Time: f.Now, Problems: problems}
	if out.Problems == nil {
		out.Problems = []sourceProblem{}
	}
	out.Problems = append(out.Problems, wrongComponents(w.Dir, f.Sources)...)
	if list := disabledList(f.Sources); disabled && list != "" {
		// Lists of their own, so the first look's stay for the next time.
		more := *w
		more.Dir = filepath.Join(w.Dir, "off")
		defer func() { _ = os.RemoveAll(more.Dir) }()
		if out.Disabled, err = more.newer(ctx, f, list); err != nil {
			return err
		}
	} else {
		var last Check
		if b, err := readFile(filepath.Join(w.Dir, CheckFile), 16<<20); err == nil && json.Unmarshal(b, &last) == nil {
			out.Disabled = last.Disabled
		}
	}
	return w.save(CheckFile, out)
}

func (w *Worker) newer(ctx context.Context, f *facts, list string) (map[string]Newer, error) {
	conf, src := filepath.Join(w.Dir, safeexec.AptConf), filepath.Join(w.Dir, "off.sources")
	for _, d := range []string{"lists/partial", "archives/partial"} {
		if err := os.MkdirAll(filepath.Join(w.Dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(src, []byte(list), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(conf, []byte(aptConf(w.Dir, true, src)), 0o600); err != nil {
		return nil, err
	}
	if res, err := w.Run(ctx, "apt-get-check", safeexec.AptCheck(conf)...); err != nil && res.ExitCode == 0 {
		return nil, err
	}
	pol, err := w.policies(ctx, "apt-cache-check-policies", safeexec.AptCheckPolicies(conf, w.names(f)))
	if err != nil {
		return nil, err
	}
	out := map[string]Newer{}
	for _, p := range f.Packages {
		n := f.name(p)
		if q := pol[n]; q != nil {
			if v := newest(q); v != nil && debver.Compare(v.Version, p.Version) > 0 {
				out[n] = Newer{Version: v.Version, Origin: v.sources()[0]}
			}
		}
	}
	return out, nil
}

// wrongComponents compares each source's parts with the ones its signed list
// names, since apt says nothing of them when no package list is fetched.
func wrongComponents(dir string, list []Source) []sourceProblem {
	out := []sourceProblem{}
	for _, s := range list {
		if !s.Enabled || len(s.Components) == 0 {
			continue
		}
		b, err := readFile(filepath.Join(dir, "lists", listName(s.raw, s.Suite)), 4<<20)
		if err != nil {
			continue
		}
		for l := range strings.SplitSeq(string(b), "\n") {
			v, ok := strings.CutPrefix(l, "Components: ")
			if !ok {
				continue
			}
			have := map[string]bool{}
			for c := range strings.FieldsSeq(v) {
				have[c] = true
				have[c[strings.LastIndexByte(c, '/')+1:]] = true // "updates/main"
			}
			for _, c := range s.Components {
				if !have[c] {
					out = append(out, sourceProblem{URI: s.URI, Suite: s.Suite, Problem: Problem{Kind: SourceComponent, Value: c, Detail: "Components: " + clip(v, 200)}})
					break
				}
			}
			break
		}
	}
	return out
}

// listName is the file name apt gives a source's signed list.
func listName(uri, suite string) string {
	_, rest, _ := strings.Cut(display(uri), "://")
	name := strings.TrimRight(rest, "/") + "/dists/" + suite + "/InRelease"
	name = strings.NewReplacer("_", "%5f", "~", "%7e", "@", "%40").Replace(name)
	return strings.ReplaceAll(name, "/", "_")
}

// AptConf are settings that keep apt's lists and cache in dir, with no hooks.
func AptConf(dir string) string { return aptConf(dir, true, "") }
