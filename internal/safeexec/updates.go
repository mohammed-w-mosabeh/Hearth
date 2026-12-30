package safeexec

import (
	"path"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// The commands of "Updates explained" (docs/specs/plus.md C2, SECURITY S30).
// They only read, run as the user, and answer in the C locale.

var debVersionRe = lazyre.New(`^[0-9][A-Za-z0-9.+~:-]{0,127}$`)

// DebVersion validates a Debian version number.
func DebVersion(s string) error {
	if !debVersionRe.MatchString(s) {
		return invalid("%q is not a Debian version", s)
	}
	return nil
}

func debNameVersion(s string) error {
	name, version, ok := strings.Cut(s, "=")
	if !ok {
		return invalid("%q names no version", s)
	}
	if err := DebPackageArch(name); err != nil {
		return err
	}
	return DebVersion(version)
}

// maxNames bounds how many packages one question names.
const maxNames = 12000

func names(args []string, valid func(string) error) error {
	if len(args) == 0 || len(args) > maxNames {
		return invalid("1 to %d packages", maxNames)
	}
	for _, a := range args {
		if err := valid(a); err != nil {
			return err
		}
	}
	return nil
}

func prefixed(prefix []string, rest func([]string) error) func([]string) error {
	return func(args []string) error {
		if len(args) < len(prefix) || !slices.Equal(args[:len(prefix)], prefix) {
			return invalid("not the fixed options")
		}
		return rest(args[len(prefix):])
	}
}

var (
	aptPlainPrefix = []string{"-s", "-q", "-o", "Debug::NoLocking=true"}
	// AptPlainUpgrade simulates "apt-get upgrade".
	AptPlainUpgrade = append(slices.Clone(aptPlainPrefix), "upgrade")
	aptTryPrefix    = append(slices.Clone(aptPlainPrefix), "install")
	aptShowPrefix   = []string{"-q", "show"}
	// AptUnattended prints which sources automatic updates may use, and
	// nothing else of apt's settings.
	AptUnattended = []string{"dump", "--no-empty", "--format", "%f %v%n",
		"Unattended-Upgrade::Origins-Pattern", "Unattended-Upgrade::Allowed-Origins", "Unattended-Upgrade::Package-Blacklist"}
)

// AptTry simulates the installation of one package at one version.
func AptTry(name, version string) []string {
	return append(slices.Clone(aptTryPrefix), name+"="+version)
}

func aptTryArgs(args []string) error {
	return prefixed(aptTryPrefix, func(a []string) error {
		if len(a) != 1 {
			return invalid("one package")
		}
		return debNameVersion(a[0])
	})(args)
}

// AptPolicies asks for the version tables of many packages.
func AptPolicies(pkgs []string) []string { return append(slices.Clone(aptPolicyPrefix), pkgs...) }

func aptPoliciesArgs(args []string) error {
	return prefixed(aptPolicyPrefix, func(a []string) error { return names(a, DebPackageArch) })(args)
}

// AptShow asks for the records of packages, each "name=version".
func AptShow(pkgs []string) []string { return append(slices.Clone(aptShowPrefix), pkgs...) }

func aptShowArgs(args []string) error {
	return prefixed(aptShowPrefix, func(a []string) error { return names(a, debNameVersion) })(args)
}

// AptConf is the name of the settings file of a private look at the sources.
const AptConf = "apt.conf"

func confOption(s string) error {
	p, ok := strings.CutPrefix(s, "-c=")
	if !ok || !path.IsAbs(p) || path.Clean(p) != p || path.Base(p) != AptConf || strings.ContainsAny(p, "\n\x00") || !strings.Contains(p, "/hearth/") {
		return invalid("not Hearth's own settings file")
	}
	return nil
}

// AptCheck fetches the lists of sources into a folder of the user's own, by
// a settings file that Hearth wrote. The system's lists stay as they are.
func AptCheck(conf string) []string { return []string{"-c=" + conf, "-q", "update"} }

// AptCheckPolicies asks for version tables from that folder.
func AptCheckPolicies(conf string, pkgs []string) []string {
	return append([]string{"-c=" + conf}, AptPolicies(pkgs)...)
}

func aptCheckPoliciesArgs(args []string) error {
	if len(args) == 0 {
		return invalid("no settings file")
	}
	if err := confOption(args[0]); err != nil {
		return err
	}
	return aptPoliciesArgs(args[1:])
}
