package fusha

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

// command brings back what a project's tools make: chosen by the kind of
// project and by which lock file it has, never by text inside the project.
type command struct {
	typ  string   // the project type
	file string   // the lock file it needs; "": any
	argv []string // nil: nothing Hearth can run (an editor makes it)
}

// The first match of a type counts.
var commands = []command{
	{"node", "pnpm-lock.yaml", []string{"pnpm", "install", "--frozen-lockfile"}},
	{"node", ".yarnrc.yml", []string{"yarn", "install", "--immutable"}},
	{"node", "yarn.lock", []string{"yarn", "install", "--frozen-lockfile"}},
	{"node", "bun.lock", []string{"bun", "install", "--frozen-lockfile"}},
	{"node", "bun.lockb", []string{"bun", "install", "--frozen-lockfile"}},
	{"node", "package-lock.json", []string{"npm", "ci"}},
	{"node", "npm-shrinkwrap.json", []string{"npm", "ci"}},
	{"node", "", []string{"npm", "install"}},
	{"php", "", []string{"composer", "install"}},
	{"python", "uv.lock", []string{"uv", "sync"}},
	{"python", "poetry.lock", []string{"poetry", "install"}},
	{"python", "pdm.lock", []string{"pdm", "install"}},
	{"python", "Pipfile.lock", []string{"pipenv", "sync"}},
	{"rust", "", []string{"cargo", "build"}},
	{"maven", "", []string{"mvn", "compile"}},
	{"gradle", "", []string{"gradle", "assemble"}},
	{"dotnet", "", []string{"dotnet", "build"}},
	{"dart", "", []string{"dart", "pub", "get"}},
	{"elixir", "", []string{"mix", "deps.get"}},
	{"zig", "", []string{"zig", "build"}},
	{"swift", "", []string{"swift", "build"}},
	{"terraform", "", []string{"terraform", "init"}},
	{"haskell", "stack.yaml", []string{"stack", "build"}},
	{"haskell", "", []string{"cabal", "build"}},
	{"scala", "", []string{"sbt", "compile"}},
	{"ocaml", "", []string{"dune", "build"}},
}

// rebuildArgv is the command for a type, or nil.
func rebuildArgv(typ string, files []string) []string {
	for _, c := range commands {
		if c.typ == typ && (c.file == "" || slices.Contains(files, c.file)) {
			return c.argv
		}
	}
	return nil
}

// installs are the kinds whose command fetches packages and builds nothing,
// with the folders it makes.
var installs = map[string][]string{
	"node": {"node.node_modules"}, "php": {"php.vendor"}, "python": {"python.venv"}, "elixir": {"elixir.deps"},
	"terraform": {"terraform.terraform"}, "dart": {"dart.dart_tool"},
}

// hint is the command that brings back the folder of a rule, or "".
func hint(r scan.Rule, files []string) string {
	if only, ok := installs[r.Type]; ok && !slices.Contains(only, r.ID) {
		return ""
	}
	return strings.Join(rebuildArgv(r.Type, files), " ")
}

// projectArgv is the command for a project: that of the first of its types,
// in the order above, whose program is installed.
func (s *Service) projectArgv(types, files []string) (argv []string, path string) {
	for _, c := range commands {
		if !slices.Contains(types, c.typ) {
			continue
		}
		if a := rebuildArgv(c.typ, files); a != nil {
			if p := s.tool(a[0]); p != "" {
				return a, p
			}
		}
	}
	return nil, ""
}

// tool finds a program where the user's shell would.
func (s *Service) tool(name string) string {
	if s.cfg.Path == nil {
		return ""
	}
	for _, d := range s.cfg.Path() {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// RebuildPreview is the command a click would run.
type RebuildPreview struct {
	Token   string `json:"token"`
	Command string `json:"command"`
	Metered bool   `json:"metered"`
}

// ErrNoProject is for a project that is gone or has no command.
var ErrNoProject = errors.New("there is no such project, or no command that rebuilds it")

func (s *Service) rebuildOf(ctx context.Context, id int64) (dir string, argv []string, path string, err error) {
	var types, files string
	err = s.cfg.DB.QueryRowContext(ctx, `SELECT root_path, types, files FROM fusha_projects WHERE id = ?`, id).Scan(&dir, &types, &files)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, "", ErrNoProject
	}
	if err != nil {
		return "", nil, "", err
	}
	argv, path = s.projectArgv(list(types), list(files))
	if argv == nil {
		return "", nil, "", ErrNoProject
	}
	// The folder may be another one by now.
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		return "", nil, "", ErrNoProject
	}
	return dir, argv, path, nil
}

func list(text string) []string {
	var out []string
	_ = json.Unmarshal([]byte(text), &out)
	return out
}

func rebuildGrant(id int64, dir, path string, argv []string) string {
	return fmt.Sprintf("rebuild %d %q %q %q", id, dir, path, argv)
}

// PreviewRebuild shows the command and gives a token for it.
func (s *Service) PreviewRebuild(ctx context.Context, id int64) (RebuildPreview, error) {
	dir, argv, path, err := s.rebuildOf(ctx, id)
	if err != nil {
		return RebuildPreview{}, err
	}
	return RebuildPreview{Token: s.issue(rebuildGrant(id, dir, path, argv)), Command: strings.Join(argv, " "), Metered: s.metered(ctx)}, nil
}

// Rebuild starts the previewed command in the project's folder and returns
// at once.
func (s *Service) Rebuild(ctx context.Context, id int64, token string) error {
	dir, argv, path, err := s.rebuildOf(ctx, id)
	if err != nil {
		return err
	}
	if err := s.redeem(token, rebuildGrant(id, dir, path, argv)); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.builds[id] == "running" {
		return ErrWorking
	}
	s.builds[id] = "running"
	s.wg.Go(func() {
		_, err := s.cfg.Run(s.life, pkgs.Job{Desc: "Rebuild " + filepath.Base(dir), Path: path, Argv: argv, Dir: dir,
			Env: []string{"PATH=" + strings.Join(s.cfg.Path(), ":")}, Stop: true})
		state, why := "done", ""
		if err != nil {
			state, why = "failed", "the command failed"
			s.cfg.Log.Warn("fusha: rebuild", "project", dir, "err", err)
		}
		end, cancel := context.WithTimeout(context.WithoutCancel(s.life), time.Minute)
		defer cancel()
		s.audit(end, "fusha.rebuild", dir, why)
		s.mu.Lock()
		s.builds[id] = state
		s.mu.Unlock()
		s.publish(Scan{Status: "done"}) // so that the page loads its lists again
	})
	return nil
}

func (s *Service) metered(ctx context.Context) bool {
	return s.cfg.Metered != nil && s.cfg.Metered(ctx)
}
