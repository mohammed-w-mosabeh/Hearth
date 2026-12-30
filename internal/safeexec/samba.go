package safeexec

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// The commands around Samba (docs/specs/plus.md C6, SECURITY S35). A password
// goes in through standard input, never as an argument or a variable.

var (
	unixNameRe  = lazyre.New(`^[a-z_][a-z0-9_-]{0,31}$`)
	shareNameRe = lazyre.New(`^[A-Za-z0-9_][A-Za-z0-9 _.-]{0,58}[A-Za-z0-9_-]?$`)
	smbHostRe   = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
)

// UnixName accepts the name of a local account as Debian makes them.
func UnixName(s string) error {
	if !unixNameRe.MatchString(s) {
		return fmt.Errorf("%w: not an account name", ErrInvalidArg)
	}
	return nil
}

// ShareName accepts a share's name: letters, digits, spaces and _ . -
func ShareName(s string) error {
	if !shareNameRe.MatchString(s) {
		return fmt.Errorf("%w: not a share name", ErrInvalidArg)
	}
	return nil
}

func service(s string) error {
	rest, ok := strings.CutPrefix(s, "//")
	host, share, ok2 := strings.Cut(rest, "/")
	if !ok || !ok2 || !smbHostRe.MatchString(host) {
		return fmt.Errorf("%w: not a share's address", ErrInvalidArg)
	}
	return ShareName(share)
}

func init() {
	for name, s := range map[string]Spec{
		"smbstatus":     {Paths: []string{"/usr/bin/smbstatus"}, Validate: exactly(Literal("--json")), Timeout: 10 * time.Second, MaxOutput: 4 << 20},
		"pdbedit-list":  {Paths: []string{"/usr/bin/pdbedit"}, Validate: exactly(Literal("-L"), Literal("-v")), Timeout: 10 * time.Second},
		"smbpasswd-set": {Paths: []string{"/usr/bin/smbpasswd"}, Validate: exactly(Literal("-s"), Literal("-a"), UnixName), Timeout: 15 * time.Second},
		"testparm":      {Paths: []string{"/usr/bin/testparm"}, Validate: exactly(Literal("-s"), Literal("-v")), Timeout: 10 * time.Second},
		// The test of a share, as a client would do it. The password comes on
		// standard input; without one it is tried as nobody.
		"smbclient-test": {
			Paths: []string{"/usr/bin/smbclient"}, SetEnv: []string{"PASSWD_FD=0"}, Timeout: 20 * time.Second,
			Validate: exactly(Literal("-U"), UnixName, Literal("-t"), Literal("10"), Literal("-c"), Literal("ls"), service),
		},
		"smbclient-nobody": {
			Paths: []string{"/usr/bin/smbclient"}, Timeout: 20 * time.Second,
			Validate: exactly(Literal("-N"), Literal("-t"), Literal("10"), Literal("-c"), Literal("ls"), service),
		},
	} {
		allowlist[name] = s
	}
}

// SambaPassword checks a password for smbpasswd: 8 to 127 bytes of text on
// one line.
func SambaPassword(s string) error {
	if len(s) < 8 || len(s) > 127 || !utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: a password has 8 to 127 characters on one line", ErrInvalidArg)
	}
	return nil
}

// takesInput are the commands RunInput may run.
var takesInput = []string{"smbpasswd-set", "smbclient-test"}

// RunInput is Run with input on the command's standard input, for a secret
// that must not be an argument. Neither the result's errors nor the log carry
// it.
func RunInput(ctx context.Context, input []byte, name string, args ...string) (Result, error) {
	spec, ok := allowlist[name]
	if !ok || !slices.Contains(takesInput, name) {
		return Result{}, fmt.Errorf("%w: %q", ErrUnknownCommand, name)
	}
	spec.in = input
	return run(ctx, spec, args)
}
