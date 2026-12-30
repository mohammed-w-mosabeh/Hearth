package safeexec

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// ErrInvalidArg is wrapped by every validator failure.
var ErrInvalidArg = errors.New("safeexec: invalid argument")

// Validator checks a single argument. It returns nil only for values that are
// safe to pass to the command at that position.
type Validator func(string) error

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArg, fmt.Sprintf(format, a...))
}

// baseCheck applies to every argument: valid UTF-8, no control characters
// (including NUL and newlines), bounded length.
func baseCheck(s string) error {
	if len(s) > 4096 {
		return invalid("argument too long (%d bytes)", len(s))
	}
	if !utf8.ValidString(s) {
		return invalid("argument is not valid UTF-8")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return invalid("argument contains control character %U", r)
		}
	}
	return nil
}

// noOption rejects values that a command could parse as an option (SECURITY S8).
func noOption(s string) error {
	if strings.HasPrefix(s, "-") {
		return invalid("%q looks like an option", s)
	}
	return nil
}

// Literal returns a validator that accepts exactly want. It is the only way
// a fixed option such as "--user" can appear in an argument list.
func Literal(want string) Validator {
	return func(s string) error {
		if s != want {
			return invalid("want %q, got %q", want, s)
		}
		return nil
	}
}

// OneOf returns a validator that accepts exactly one of wants.
func OneOf(wants ...string) Validator {
	return func(s string) error {
		for _, w := range wants {
			if s == w {
				return nil
			}
		}
		return invalid("want one of %q, got %q", wants, s)
	}
}

var debPackageRe = lazyre.New(`^[a-z0-9][a-z0-9+.-]+$`)

// DebPackage validates a Debian package name (Debian Policy 5.6.1).
func DebPackage(s string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if !debPackageRe.MatchString(s) {
		return invalid("%q is not a Debian package name", s)
	}
	return nil
}

var debArchRe = lazyre.New(`^[a-z0-9][a-z0-9-]{0,31}$`)

// DebPackageArch validates a Debian package name, optionally with
// ":arch", as dpkg and apt name an installed package.
func DebPackageArch(s string) error {
	name, arch, ok := strings.Cut(s, ":")
	if err := DebPackage(name); err != nil {
		return err
	}
	if ok && !debArchRe.MatchString(arch) {
		return invalid("%q is not a Debian architecture", arch)
	}
	return nil
}

var programNameRe = lazyre.New(`^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,127}$`)

// ProgramName validates the file name of a program in PATH.
func ProgramName(s string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if !programNameRe.MatchString(s) {
		return invalid("%q is not a program name", s)
	}
	return nil
}

var (
	calendarRe = lazyre.New(`^[A-Za-z0-9*][A-Za-z0-9 ,:.*/~+_-]{0,199}$`)
	spanRe     = lazyre.New(`^(?:[0-9]{1,9} ?(?:usec|us|msec|ms|seconds|second|sec|s|minutes|minute|min|m|hours|hour|hr|h|days|day|d|weeks|week|w|months|month|M|years|year|y) ?){1,6}$`)
)

// CalendarExpr checks the characters of a systemd OnCalendar expression
// (systemd.time(7)); systemd-analyze calendar decides what it means.
func CalendarExpr(s string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if !calendarRe.MatchString(s) || strings.Contains(s, "  ") || strings.TrimSpace(s) != s {
		return invalid("%q is not a calendar expression", s)
	}
	return nil
}

// TimeSpan checks a systemd time span ("5min", "1h 30min").
func TimeSpan(s string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if !spanRe.MatchString(s) || strings.TrimSpace(s) != s {
		return invalid("%q is not a time span", s)
	}
	return nil
}

var unitSuffixes = []string{
	".service", ".socket", ".device", ".mount", ".automount", ".swap",
	".target", ".path", ".timer", ".slice", ".scope",
}

// UnitName validates a systemd unit name per systemd.unit(5): at most 255
// bytes, characters [A-Za-z0-9:_.\-@], a known type suffix, and at most one
// "@" separating template and instance. Names starting with "-" are rejected
// even though systemd allows "-.mount", because they would parse as options.
func UnitName(s string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if err := noOption(s); err != nil {
		return err
	}
	if len(s) > 255 {
		return invalid("unit name too long")
	}
	for _, r := range s {
		if !isUnitChar(r) {
			return invalid("unit name %q contains %q", s, r)
		}
	}
	var suffix string
	for _, suf := range unitSuffixes {
		if strings.HasSuffix(s, suf) {
			suffix = suf
			break
		}
	}
	if suffix == "" {
		return invalid("unit name %q has no valid type suffix", s)
	}
	prefix := strings.TrimSuffix(s, suffix)
	if prefix == "" {
		return invalid("unit name %q has an empty prefix", s)
	}
	if n := strings.Count(prefix, "@"); n > 1 {
		return invalid("unit name %q has more than one @", s)
	} else if n == 1 && strings.HasPrefix(prefix, "@") {
		return invalid("unit name %q has an empty template prefix", s)
	}
	return nil
}

func isUnitChar(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune(`:_.\-@`, r)
}

var containerIDRe = lazyre.New(`^[a-f0-9]{12,64}$`)

var diskNameRe = lazyre.New(`^(?:sd[a-z]{1,3}|nvme[0-9]{1,3}n[0-9]{1,3})$`)

// DiskName accepts the kernel's name for a whole SATA, SAS or NVMe disk
// (sda, nvme0n1). Partitions (sda1, nvme0n1p1) do not match, nor do loop,
// RAM and optical devices, which have no SMART.
func DiskName(s string) error {
	if !diskNameRe.MatchString(s) {
		return invalid("not a whole disk: %q", s)
	}
	return nil
}

// WholeDisk accepts /dev/<DiskName>.
func WholeDisk(s string) error {
	name, ok := strings.CutPrefix(s, "/dev/")
	if !ok {
		return invalid("not a disk device: %q", s)
	}
	return DiskName(name)
}

// ContainerID validates a short or full Docker container/image ID.
func ContainerID(s string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if !containerIDRe.MatchString(s) {
		return invalid("%q is not a container ID", s)
	}
	return nil
}

// PathUnder returns a validator that accepts absolute, already-clean paths
// equal to or inside one of roots. Roots must themselves be absolute and clean.
// Symlinks are not resolved here; callers that open the path must do so.
func PathUnder(roots ...string) Validator {
	for _, r := range roots {
		if !filepath.IsAbs(r) || filepath.Clean(r) != r {
			panic(fmt.Sprintf("safeexec: root %q must be absolute and clean", r))
		}
	}
	return func(s string) error {
		if err := baseCheck(s); err != nil {
			return err
		}
		if !filepath.IsAbs(s) {
			return invalid("path %q is not absolute", s)
		}
		if filepath.Clean(s) != s {
			return invalid("path %q is not clean", s)
		}
		for _, r := range roots {
			if s == r || strings.HasPrefix(s, r+"/") || r == "/" {
				return nil
			}
		}
		return invalid("path %q is outside allowed roots", s)
	}
}

// HTTPURL validates an absolute http(s) URL with a host and no credentials.
func HTTPURL(s string) error { return linkURL(s, "http", "https") }

// LinkURL is HTTPURL plus the app links a service of the Launcher may have
// (SECURITY S27): ssh, sftp, smb, vnc and rdp, with a plain host.
func LinkURL(s string) error { return linkURL(s, "http", "https", "ssh", "sftp", "smb", "vnc", "rdp") }

func linkURL(s string, schemes ...string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if err := noOption(s); err != nil {
		return err
	}
	if strings.ContainsAny(s, " \\") {
		return invalid("URL %q contains a space or backslash", s)
	}
	u, err := url.Parse(s)
	if err != nil {
		return invalid("URL %q does not parse", s)
	}
	if !slices.Contains(schemes, u.Scheme) {
		return invalid("URL %q is not one of %v", s, schemes)
	}
	if u.Host == "" || u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-") {
		return invalid("URL %q has no host", s)
	}
	if u.User != nil {
		return invalid("URL %q contains credentials", s)
	}
	if u.Opaque != "" {
		return invalid("URL %q is opaque", s)
	}
	return nil
}

// composeProjectRe is a Compose project name.
var composeProjectRe = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,127}$`)

// composeConfigArgs accepts one shape: compose --project-name NAME
// --project-directory DIR --file F [--file F]... (at most 4) config --format json.
func composeConfigArgs(args []string) error {
	const head, tail = 5, 3
	if len(args) < head+2+tail || (len(args)-head-tail)%2 != 0 || len(args) > head+8+tail {
		return invalid("wrong number of arguments")
	}
	abs := PathUnder("/")
	for i, want := range map[int]string{0: "compose", 1: "--project-name", 3: "--project-directory"} {
		if args[i] != want {
			return invalid("argument %d is not %q", i, want)
		}
	}
	if !composeProjectRe.MatchString(args[2]) {
		return invalid("%q is not a Compose project name", args[2])
	}
	if err := abs(args[4]); err != nil {
		return err
	}
	rest := args[head : len(args)-tail]
	for i := 0; i < len(rest); i += 2 {
		if rest[i] != "--file" {
			return invalid("expected --file, got %q", rest[i])
		}
		if err := abs(rest[i+1]); err != nil {
			return err
		}
	}
	if !slices.Equal(args[len(args)-tail:], []string{"config", "--format", "json"}) {
		return invalid("expected config --format json")
	}
	return nil
}
