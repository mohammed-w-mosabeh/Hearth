// Package clean is Fusha's delete engine (docs/specs/fusha.md section 5,
// SECURITY S16m, S16n). It runs as the user in a process of its own,
// "hearthd fusha-work", since hearthd may not write to the home. Every
// target is a path with the device, inode and creation time seen when it was
// found, and is looked at again right before it is moved.
package clean

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Reason is why something is left alone, as a code the page has words for.
type Reason string

// Reasons.
const (
	Gone        Reason = "gone"
	Changed     Reason = "changed"
	Git         Reason = "git"
	Secret      Reason = "secret"
	Busy        Reason = "in_use"
	Protected   Reason = "protected"
	Foreign     Reason = "foreign"
	NoTrash     Reason = "no_trash"
	Taken       Reason = "taken"
	Interrupted Reason = "interrupted"
	Failed      Reason = "error"
)

func (r Reason) Error() string { return string(r) }

// Guard knows what is never touched (spec 5.2).
type Guard struct {
	home   string
	shared []string // these folders themselves; what is in them is fine
	sealed []string // these and all they hold
}

// Folders of the home that many programs share.
var sharedDirs = []string{
	".config", ".local", ".local/share", ".local/state", ".local/bin", ".local/lib", ".cache", ".var", ".var/app", "snap",
	"Desktop", "Documents", "Downloads", "Music", "Pictures", "Public", "Templates", "Videos", "Projects", "Dropbox",
}

// Folders and files of the home with keys, passwords and settings.
var sealedDirs = []string{
	".ssh", ".gnupg", ".pki", ".password-store", ".aws", ".azure", ".kube", ".mozilla", ".thunderbird", ".config/gcloud", ".config/gh",
	".config/autostart", ".config/systemd", ".config/dconf", ".config/gtk-3.0", ".config/gtk-4.0", ".config/hearth",
	".local/share/Trash", ".local/share/keyrings", ".local/share/applications", ".local/share/hearth", ".local/share/flatpak",
	".local/share/containers", ".local/state/hearth", ".cache/hearth", ".git", ".bashrc", ".profile", ".zshrc", ".netrc", ".gitconfig", ".git-credentials",
}

// NewGuard returns the rules for a home. own are Hearth's folders, and user
// the XDG user folders, which can have other names.
func NewGuard(home string, own, user []string) Guard {
	g := Guard{home: home}
	for _, d := range sharedDirs {
		g.shared = append(g.shared, filepath.Join(home, d))
	}
	for _, d := range user {
		if d != "" {
			g.shared = append(g.shared, filepath.Clean(d))
		}
	}
	for _, d := range sealedDirs {
		g.sealed = append(g.sealed, filepath.Join(home, d))
	}
	for _, d := range own {
		if d != "" {
			g.sealed = append(g.sealed, filepath.Clean(d))
		}
	}
	return g
}

// CleanPath says whether p is an absolute path in its shortest form.
func CleanPath(p string) bool {
	return len(p) <= 4096 && filepath.IsAbs(p) && filepath.Clean(p) == p && utf8.ValidString(p) && !strings.ContainsFunc(p, unicode.IsControl)
}

// Path says whether p may ever be removed. known is for what the catalog or
// a project marker names exactly: only that may be hidden or in a hidden
// folder, where programs keep their settings.
func (g Guard) Path(p string, known bool) bool {
	if !CleanPath(p) || !CleanPath(g.home) || g.home == "/" {
		return false
	}
	rel, ok := strings.CutPrefix(p, g.home+"/")
	if !ok || rel == "" {
		return false
	}
	if name, cache := strings.CutPrefix(rel, ".cache/"); cache && !strings.HasPrefix(name, ".") && !strings.Contains(name, "/") {
		known = true // a program's own cache folder, whichever it is
	}
	if !known && (strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.")) {
		return false
	}
	for _, d := range g.shared {
		if within(d, p) { // p is it, or holds it
			return false
		}
	}
	for _, d := range g.sealed {
		if within(d, p) || within(p, d) {
			return false
		}
	}
	// A repository's own data, wherever it is.
	return !slices.Contains(strings.Split(rel, "/"), ".git") && !secretName(filepath.Base(p))
}

// within says whether p is dir or below it.
func within(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

// secretName says whether a file of this name may hold a key or a password.
func secretName(name string) bool {
	n := strings.ToLower(name)
	switch filepath.Ext(n) {
	case ".pem", ".key", ".p12", ".pfx", ".kdbx", ".jks", ".keystore", ".gpg", ".asc", ".ppk", ".ovpn":
		return true
	case ".example", ".sample", ".template", ".dist", ".pub":
		return false
	}
	if n == ".env" || strings.HasPrefix(n, ".env.") {
		return true
	}
	for _, p := range []string{"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", ".netrc", ".npmrc", ".pypirc", ".git-credentials", ".pgpass", ".htpasswd"} {
		if n == p {
			return true
		}
	}
	return false
}
