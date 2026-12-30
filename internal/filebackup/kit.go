package filebackup

import (
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

func kitName(id string) string { return "hearth-recovery-kit-" + id + ".txt" }

// Kit is a backup's recovery kit.
type Kit = restic.Kit

func kitOf(p Plan, host, password string, now time.Time) (*Kit, error) {
	return restic.KitFor{File: kitName(p.ID), Name: p.Name, Target: p.Target, Host: host, Password: password, Now: now,
		Holds: []string{
			"Whoever has this page can read all your backed up files. Without the",
			"password nobody can, not even you. Keep it on paper, or on something that",
			"is not this computer and not inside this backup."},
		After: []string{"The files are then in the folder \"restored\", with their full paths below it."}}.Kit()
}
