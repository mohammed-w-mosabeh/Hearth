// Command hearth-tabib is Tabib's command line, for a terminal
// (docs/specs/hissa-tabib.md, sections 5.7 and 8.1).
//
//	sudo hearth-tabib status
//	sudo hearth-tabib revert <id>
//	sudo hearth-tabib revert-all
//	sudo hearth-tabib capture [--out dir]
//
// status and the reverts read the restore points under
// /var/lib/hearth/tabib and need neither Hearth nor its helpers nor a
// message bus, so they work from a rescue shell.
//
// capture saves what the probes read as a fixture tree, dir/<model>/, for
// the tests in internal/helper/fixd. It changes nothing on the system and
// leaves out serial numbers, addresses, the hostname and the user's name.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd/fix"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/version"
)

// buildVersion is set by make (scripts/version.sh).
var buildVersion string

const usage = `usage: hearth-tabib status
       hearth-tabib revert <id>
       hearth-tabib revert-all
       hearth-tabib capture [--out dir]
       hearth-tabib version

status      list the hardware fixes and their state
revert      undo one fix by its number
revert-all  undo every fix, the newest first
capture     save what the hardware probes read as a test fixture, dir/<model>/
            (default dir: testdata/sysroots). Run it as root to include
            the kernel log. Read the files before you share them.

Undoing needs root.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = io.WriteString(stderr, usage)
		return 2
	}
	switch args[0] {
	case "capture":
		return capture(ctx, args[1:], &fixd.Live{}, stdout, stderr)
	case "status", "revert", "revert-all":
		if os.Geteuid() != 0 {
			_, _ = fmt.Fprintf(stderr, "hearth-tabib: %s needs root: sudo hearth-tabib %s\n", args[0], args[0])
			return 1
		}
		return fixes(ctx, fix.New("/", fix.StateDir), &audit.Writer{Path: proto.AuditLog}, args, stdout, stderr)
	case "version":
		_, _ = fmt.Fprintln(stdout, version.Of(buildVersion))
		return 0
	case "help", "-h", "--help":
		_, _ = io.WriteString(stdout, usage)
		return 0
	}
	_, _ = fmt.Fprintf(stderr, "hearth-tabib: unknown command %q\n%s", args[0], usage)
	return 2
}

func capture(ctx context.Context, args []string, src fixd.Sources, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("capture", flag.ContinueOnError)
	fl.SetOutput(stderr)
	out := fl.String("out", filepath.Join("testdata", "sysroots"), "folder that gets a <model> folder")
	from := fl.String("root", "/", "root to read (for tests)")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if fl.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "hearth-tabib: unexpected argument %q\n", fl.Arg(0))
		return 2
	}
	dir, files, err := save(ctx, *from, *out, src)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "hearth-tabib: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "%d files in %s\n", len(files), dir)
	log := false
	for _, f := range files {
		_, _ = fmt.Fprintln(stdout, "  "+f)
		log = log || f == fixd.KernelLogFile
	}
	if !log {
		_, _ = fmt.Fprintln(stdout, "The kernel log could not be read: run as root to include it.")
	}
	_, _ = fmt.Fprintln(stdout, "Read these files before you share them.")
	return 0
}

// save writes a new folder out/<model>. Everything goes through os.Root:
// as root, a link planted in out must not redirect a write.
func save(ctx context.Context, from, out string, src fixd.Sources) (string, []string, error) {
	r, err := sysroot.Open(from)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = r.Close() }()
	name := fixd.TreeName(r)
	if err := os.MkdirAll(out, 0o755); err != nil { // #nosec G301 -- fixtures for a repository, nothing private
		return "", nil, err
	}
	parent, err := os.OpenRoot(out)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = parent.Close() }()
	dir := filepath.Join(out, name)
	if err := parent.Mkdir(name, 0o755); errors.Is(err, fs.ErrExist) {
		return "", nil, fmt.Errorf("%s exists: move it away first", dir)
	} else if err != nil {
		return "", nil, err
	}
	tree, err := parent.OpenRoot(name)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = tree.Close() }()
	files, err := fixd.Capture(ctx, &fixd.Env{Root: r, Sources: src}, tree, os.Getenv("SUDO_USER"), os.Getenv("USER"))
	if err != nil {
		return "", nil, err
	}
	return dir, files, giveBack(parent, name)
}

// giveBack hands the new folder to the user who ran sudo.
func giveBack(parent *os.Root, name string) error {
	uid, err1 := strconv.Atoi(os.Getenv("SUDO_UID"))
	gid, err2 := strconv.Atoi(os.Getenv("SUDO_GID"))
	if os.Geteuid() != 0 || err1 != nil || err2 != nil || uid < 1 || gid < 1 {
		return nil
	}
	return fs.WalkDir(parent.FS(), name, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return parent.Lchown(p, uid, gid)
	})
}
