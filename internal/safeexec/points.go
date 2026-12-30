package safeexec

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// The commands of restore points (docs/specs/plus.md C3, SECURITY S31). They
// run as root in units of their own. Every folder is fixed here; what changes
// is names and versions out of dpkg's own list.

// The folders the units work in.
const (
	// PointsFetch is where apt puts what it fetches. The unit has a /var/tmp
	// of its own, which apt's unprivileged user can reach.
	PointsFetch = "/var/tmp/hearth-points"
	// PointsStage holds the package files of a rollback under the names apt
	// expects, in root's own folder.
	PointsStage = "/var/lib/hearth/points/stage"
)

var (
	snapshotRe   = lazyre.New(`^\d{8}T\d{6}Z$`)
	stageRe      = lazyre.New(`^` + regexp.QuoteMeta(PointsStage) + `/[a-z0-9][a-z0-9+.-]*_[A-Za-z0-9.+~%-]+_[a-z0-9-]+\.deb$`)
	pointsConf   = "-c=" + PointsFetch + "/" + AptConf
	pointsTail   = []string{"-b", "-q", "-n", "20", "-o", "cat", "--no-pager", "-u"}
	rollbackOpts = []string{"-q", "--allow-downgrades", "--allow-change-held-packages", "--no-install-recommends",
		// No source is read: what is not saved cannot slip in, and nothing is
		// fetched. (With --no-download apt refuses local files.)
		"-o", "Dir::Etc::sourcelist=/dev/null", "-o", "Dir::Etc::sourceparts=/dev/null", "-o", "APT::Sandbox::User=root",
		"-o", "Dpkg::Use-Pty=0", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}
	rollbackDry = append([]string{"-s", "-o", "Debug::NoLocking=true"}, append(slices.Clone(rollbackOpts), "install")...)
	rollbackRun = append([]string{"-y"}, append(slices.Clone(rollbackOpts), "install")...)
)

// PointsDownload fetches package files, each "name:arch=version", from the
// enabled sources, or from their archive as it was at a time.
func PointsDownload(snapshot string, pkgs []string) []string {
	if snapshot == "" {
		return append([]string{"-q", "download"}, pkgs...)
	}
	return append([]string{pointsConf, "-q", "--snapshot=" + snapshot, "download"}, pkgs...)
}

// PointsUpdate fetches the lists of the sources as they were at a time.
func PointsUpdate(snapshot string) []string {
	return []string{pointsConf, "-q", "--snapshot=" + snapshot, "update"}
}

// PointsRollback installs staged package files and removes packages. Dry only
// asks what would happen.
func PointsRollback(dry bool, files, remove []string) []string {
	args := slices.Clone(rollbackRun)
	if dry {
		args = slices.Clone(rollbackDry)
	}
	args = append(args, files...)
	for _, r := range remove {
		args = append(args, r+"-")
	}
	return args
}

// Full points on Btrfs (SECURITY S32): snapper's own snapshots of the root.
var (
	SnapperConfig = []string{"-c", "root", "create-config", "/"}
	// SnapperQuiet: no snapshots by the hour, which nobody asked for.
	SnapperQuiet  = []string{"-c", "root", "set-config", "TIMELINE_CREATE=no"}
	SnapperCreate = []string{"-c", "root", "create", "--type", "single", "--print-number", "--description", "Hearth restore point"}
	snapperDelete = []string{"-c", "root", "delete"}
)

// SnapperDelete deletes one snapshot.
func SnapperDelete(number int) []string {
	return append(slices.Clone(snapperDelete), strconv.Itoa(number))
}

var snapNumberRe = lazyre.New(`^[1-9]\d{0,8}$`)

func snapNumber(s string) error {
	if !snapNumberRe.MatchString(s) {
		return invalid("not the number of a snapshot")
	}
	return nil
}

func snapshotOption(s string) error {
	if id, ok := strings.CutPrefix(s, "--snapshot="); !ok || !snapshotRe.MatchString(id) {
		return invalid("not a time of an archive")
	}
	return nil
}

func pointsDownload(args []string) error {
	list := func(a []string) error { return names(a, debNameVersion) }
	if len(args) > 3 && args[0] == pointsConf {
		if err := snapshotOption(args[2]); err != nil {
			return err
		}
		return prefixed([]string{pointsConf, "-q", args[2], "download"}, list)(args)
	}
	return prefixed([]string{"-q", "download"}, list)(args)
}

func rollbackArgs(prefix []string) func([]string) error {
	return prefixed(prefix, func(args []string) error {
		return names(args, func(s string) error {
			if name, ok := strings.CutSuffix(s, "-"); ok {
				return DebPackageArch(name)
			}
			if !stageRe.MatchString(s) {
				return invalid("not a staged package file: %q", s)
			}
			return nil
		})
	})
}

// UnitTail reads the last lines of a unit's log.
func UnitTail(unit string) []string { return append(slices.Clone(pointsTail), unit) }

func unitTail(args []string) error {
	return prefixed(pointsTail, func(a []string) error {
		if len(a) != 1 {
			return invalid("one unit")
		}
		return UnitName(a[0])
	})(args)
}
