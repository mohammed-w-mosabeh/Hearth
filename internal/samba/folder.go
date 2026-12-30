package samba

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Err is a refusal; the page has words for each code.
type Err struct {
	Status int
	Code   string
	Detail string
}

func (e *Err) Error() string { return e.Code }

func no(code, detail string) error {
	return &Err{Status: http.StatusConflict, Code: code, Detail: detail}
}

// never are folders of the system. Nothing in them is shared.
var never = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/libx32", "/opt", "/proc", "/root", "/sbin", "/sys", "/snap", "/tmp", "/usr", "/var"}

// The longest look for keys. A folder that takes longer is not shared, since
// nobody could say what is in it.
const (
	maxLook  = 2_000_000
	lookTime = 20 * time.Second
)

func under(p, dir string) bool {
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

// Folder checks a folder the user wants to share and returns where it really
// is.
func (s *Service) Folder(ctx context.Context, p string) (string, error) {
	if p == "" || len(p) > maxText || !utf8.ValidString(p) || strings.IndexFunc(p, unicode.IsControl) >= 0 || !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return "", &Err{Status: http.StatusBadRequest, Code: "path"}
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", no("gone", "")
	}
	home, err := filepath.EvalSymlinks(s.c.Home)
	if err != nil {
		home = s.c.Home
	}
	if real == "/" || slices.ContainsFunc(s.c.Never, func(d string) bool { return under(real, d) }) || strings.HasPrefix(real, "/run/") && !strings.HasPrefix(real, "/run/media/") || real == "/run" {
		return "", no("system", real)
	}
	if under(home, real) {
		return "", no("home", real)
	}
	for _, part := range strings.Split(real, "/") {
		if strings.HasPrefix(part, ".") {
			return "", no("dot", real)
		}
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", no("gone", "")
	}
	if !fi.IsDir() {
		return "", no("no_folder", real)
	}
	// The home folder under another name, through a bind mount.
	if h, err := os.Stat(home); err == nil && os.SameFile(h, fi) {
		return "", no("home", real)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != s.c.UID {
		return "", no("not_mine", real)
	}
	key, err := keys(ctx, real)
	if err != nil {
		return "", err
	}
	if key != "" {
		return "", no("keys", key)
	}
	return real, nil
}

// secretDirs and secretRe are names that hold keys or passwords.
var (
	secretDirs = []string{".ssh", ".gnupg", ".pki", ".aws", ".azure", ".kube", ".docker", ".password-store", "gcloud", ".mozilla", ".thunderbird"}
	secretRe   = lazyre.New(`(?i)^(id_(rsa|dsa|ecdsa|ed25519|ecdsa_sk|ed25519_sk)|.*\.(kdbx?|p12|pfx|ppk|jks|keystore|gpg-key|ovpn)|\.env(\..+)?|\.netrc|\.pgpass|\.git-credentials|secrets\.(env|ya?ml|json)|wallet\.dat)$`)
	// maybeRe may also be a certificate or a slide show: its text decides.
	maybeRe = lazyre.New(`(?i)\.(pem|key)$`)
)

// notSecret are examples that come without values.
var notSecret = []string{".env.example", ".env.sample", ".env.template", ".env.dist"}

// keys looks for the first file or folder in dir that holds a key.
func keys(ctx context.Context, dir string) (found string, err error) {
	end, n := time.Now().Add(lookTime), 0
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if n++; n > maxLook || n%256 == 0 && (ctx.Err() != nil || time.Now().After(end)) {
			return no("too_big", "")
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		secret := false
		switch {
		case d.IsDir():
			secret = slices.Contains(secretDirs, name)
		case d.Type().IsRegular():
			secret = secretRe.MatchString(name) && !slices.Contains(notSecret, name) || maybeRe.MatchString(name) && private(p)
		}
		if secret {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	var e *Err
	if err != nil && !errors.As(err, &e) {
		return "", no("unreadable", "")
	}
	return found, err
}

// private reads the start of a file for a private key.
func private(p string) bool {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) // #nosec G304 -- a file in a folder of the user's own, only looked at
	if err != nil {
		return true // it cannot be ruled out
	}
	defer func() { _ = f.Close() }()
	b := make([]byte, 64<<10)
	n, _ := io.ReadFull(f, b)
	return strings.Contains(string(b[:n]), "PRIVATE KEY")
}

// suggest lists folders right below the home folder that can be offered.
func (s *Service) suggest() []string {
	out := []string{}
	l, _ := os.ReadDir(s.c.Home)
	for _, d := range l {
		if fi, err := d.Info(); err == nil && d.IsDir() && !strings.HasPrefix(d.Name(), ".") && len(out) < 50 {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == s.c.UID && utf8.ValidString(d.Name()) {
				out = append(out, filepath.Join(s.c.Home, d.Name()))
			}
		}
	}
	return out
}
