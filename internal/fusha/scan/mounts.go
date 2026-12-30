package scan

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type mount struct{ dev, root, point, fs string }

// Mounts lists the mount points a scan of root must not enter, network and
// virtual ones included, from a mountinfo file. A folder mounted onto itself
// is not one of them: a unit's sandbox makes such mounts (ReadWritePaths=),
// and what is below belongs to the file system being measured.
func Mounts(file, root string) ([]string, error) {
	all, err := readMounts(file)
	if err != nil {
		return nil, err
	}
	var in mount // the one root is on
	for _, m := range all {
		if under(root, m.point) && len(m.point) > len(in.point) {
			in = m
		}
	}
	var out []string
	for _, m := range all {
		if !m.onto(in) {
			out = append(out, m.point)
		}
	}
	return out, nil
}

// onDisk are the file systems on a disk of this machine.
var onDisk = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "f2fs": true, "bcachefs": true,
	"zfs": true, "jfs": true, "reiserfs": true, "vfat": true, "exfat": true, "ntfs3": true, "ntfs": true, "fuseblk": true}

// LocalMounts lists where file systems on a disk of this machine are
// mounted, leaving out folders mounted onto themselves.
func LocalMounts(file string) ([]string, error) {
	all, err := readMounts(file)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range all {
		self := false
		for _, o := range all {
			self = self || o.point != m.point && m.onto(o)
		}
		if onDisk[m.fs] && !self {
			out = append(out, m.point)
		}
	}
	return out, nil
}

// onto says whether m only shows what is there anyway in o, or is o.
func (m mount) onto(o mount) bool {
	if m.dev != o.dev || !under(m.point, o.point) {
		return false
	}
	rel, err := filepath.Rel(o.point, m.point)
	return err == nil && filepath.Join(o.root, rel) == m.root
}

func readMounts(file string) ([]mount, error) {
	b, err := os.ReadFile(file) // #nosec G304 -- mountinfo, or a test's copy
	if err != nil {
		return nil, err
	}
	var out []mount
	at := map[string]int{}
	for line := range strings.Lines(string(b)) {
		pre, post, _ := strings.Cut(line, " - ")
		f, g := strings.Fields(pre), strings.Fields(post) // id parent major:minor root mountpoint ... - type
		if len(f) < 5 || len(g) == 0 {
			continue
		}
		m := mount{dev: f[2], root: unescape(f[3]), point: unescape(f[4]), fs: g[0]}
		if i, ok := at[m.point]; ok {
			out[i] = m // the last one on a point hides the others
			continue
		}
		at[m.point] = len(out)
		out = append(out, m)
	}
	return out, nil
}

// under says whether path is dir or in it.
func under(path, dir string) bool {
	return path == dir || dir == "/" || strings.HasPrefix(path, dir+"/")
}

// unescape undoes mountinfo's octal escapes ("\\040" is a space).
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
