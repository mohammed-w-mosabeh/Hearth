package safeexec

import (
	"slices"
	"testing"
)

// Restore points name packages, versions and times; nothing else gets into a
// command of theirs (SECURITY S31).
func TestPointsCommands(t *testing.T) {
	file := PointsStage + "/app_1%3a1.0-1_amd64.deb"
	good := map[string][][]string{
		"points-download": {PointsDownload("", []string{"app:amd64=1:1.0"}), PointsDownload("20260101T000000Z", []string{"app:amd64=1:1.0", "bb=2"})},
		"points-update":   {PointsUpdate("20260101T000000Z")},
		"points-deb":      {{"-f", "/x/app_1.0_amd64.deb", "Package", "Version", "Architecture"}},
		"points-simulate": {PointsRollback(true, []string{file}, []string{"added:amd64"}), PointsRollback(true, nil, []string{"added:amd64"})},
		"points-rollback": {PointsRollback(false, []string{file}, []string{"added:amd64"})},
		"points-audit":    {{"--audit"}},
		"points-auto":     {{"auto", "app:amd64"}},
		"journalctl-tail": {UnitTail("web.service")},
		"snapper-config":  {SnapperConfig},
		"snapper-quiet":   {SnapperQuiet},
		"snapper-create":  {SnapperCreate},
		"snapper-delete":  {SnapperDelete(12)},
	}
	for name, list := range good {
		for _, args := range list {
			if err := Check(name, args...); err != nil {
				t.Errorf("%s %q: %v", name, args, err)
			}
			for i := range len(args) + 1 {
				for _, extra := range []string{"-o", "--config-file=/tmp/x", "-c=/tmp/x", "--force-all", "/tmp/a_1_all.deb", PointsStage + "/../a_1_all.deb", "a/../b", "$(id)", ""} {
					if Check(name, slices.Insert(slices.Clone(args), i, extra)...) == nil {
						t.Errorf("%s takes %q at %d", name, extra, i)
					}
				}
			}
		}
	}
	for _, bad := range []string{"", "now", "20260101T000000", "20260101T000000Z -y", "2026-01-01"} {
		if Check("points-update", PointsUpdate(bad)...) == nil || bad != "" && Check("points-download", PointsDownload(bad, []string{"a=1"})...) == nil {
			t.Errorf("time %q is taken", bad)
		}
	}
	// The simulation and the real run may not be mistaken for each other.
	if Check("points-simulate", PointsRollback(false, []string{file}, nil)...) == nil || Check("points-rollback", PointsRollback(true, []string{file}, nil)...) == nil {
		t.Error("the simulation and the run take each other's arguments")
	}
}
