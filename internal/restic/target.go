// Package restic runs restic for Hearth's backups (docs/specs/plus.md C4,
// SECURITY S33) and reads its JSON output. restic itself comes from Debian.
package restic

import (
	"context"
	"errors"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// Kinds of places a backup can go.
const (
	Folder = "folder" // on a disk that is always there
	Disk   = "disk"   // on a disk known by its file system's UUID
	SFTP   = "sftp"
	S3     = "s3"
	B2     = "b2"
	Rest   = "rest"
	Rclone = "rclone"
)

// Target is where a backup goes. It holds no secret.
type Target struct {
	Kind string `json:"kind"`
	// Path is the folder (Folder), the folder on the disk (Disk), on the
	// server (SFTP) or in the bucket or remote.
	Path   string `json:"path,omitempty"`
	UUID   string `json:"uuid,omitempty"`   // Disk
	Host   string `json:"host,omitempty"`   // SFTP
	Port   int    `json:"port,omitempty"`   // SFTP
	User   string `json:"user,omitempty"`   // SFTP
	URL    string `json:"url,omitempty"`    // S3's endpoint, or the REST server
	Bucket string `json:"bucket,omitempty"` // S3, B2
	Region string `json:"region,omitempty"` // S3
	Remote string `json:"remote,omitempty"` // Rclone
}

// Keys are what a target asks for. They are kept apart from it.
type Keys struct {
	ID     string `json:"id,omitempty"`     // access key, account or user name
	Secret string `json:"secret,omitempty"` // secret key or password
}

// ErrTarget is a target that cannot be right. Its text names the field.
type ErrTarget string

func (e ErrTarget) Error() string { return "the backup's target is not valid: " + string(e) }

var (
	uuidRe   = lazyre.New(`^[0-9A-Za-z-]{4,40}$`)
	userRe   = lazyre.New(`^[A-Za-z0-9_][A-Za-z0-9._@-]{0,63}$`)
	bucketRe = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9.-]{1,99}$`)
	regionRe = lazyre.New(`^[A-Za-z0-9-]{0,40}$`)
	remoteRe = lazyre.New(`^[A-Za-z0-9_][A-Za-z0-9_ .+@-]{0,63}$`)
	hostRe   = lazyre.New(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
)

func plain(s string, most int) bool {
	return len(s) <= most && !strings.ContainsFunc(s, unicode.IsControl) && strings.ToValidUTF8(s, "") == s
}

// inside is a clean relative path that stays where it is.
func inside(s string) bool {
	return s != "" && s != "." && plain(s, 1024) && path.Clean(s) == s && filepath.IsLocal(s)
}

// Local reports a target on this machine.
func (t Target) Local() bool { return t.Kind == Folder || t.Kind == Disk }

// Check refuses what cannot be right, and fields of another kind.
func (t Target) Check() error {
	only := Target{Kind: t.Kind, Path: t.Path}
	switch t.Kind {
	case Folder:
		if !filepath.IsAbs(t.Path) || filepath.Clean(t.Path) != t.Path || t.Path == "/" || !plain(t.Path, 1024) {
			return ErrTarget("path")
		}
	case Disk:
		only.UUID = t.UUID
		if !uuidRe.MatchString(t.UUID) {
			return ErrTarget("uuid")
		}
		if !inside(t.Path) {
			return ErrTarget("path")
		}
	case SFTP:
		only.Host, only.Port, only.User = t.Host, t.Port, t.User
		if !hostRe.MatchString(t.Host) && net.ParseIP(t.Host) == nil {
			return ErrTarget("host")
		}
		if t.Port < 0 || t.Port > 65535 {
			return ErrTarget("port")
		}
		if !userRe.MatchString(t.User) {
			return ErrTarget("user")
		}
		if !inside(strings.TrimPrefix(t.Path, "/")) {
			return ErrTarget("path")
		}
	case S3:
		only.URL, only.Bucket, only.Region = t.URL, t.Bucket, t.Region
		if u := web(t.URL); u == nil || u.Path != "" {
			return ErrTarget("url")
		}
		if !bucketRe.MatchString(t.Bucket) {
			return ErrTarget("bucket")
		}
		if !regionRe.MatchString(t.Region) {
			return ErrTarget("region")
		}
		if t.Path != "" && !inside(t.Path) {
			return ErrTarget("path")
		}
	case B2:
		only.Bucket = t.Bucket
		if !bucketRe.MatchString(t.Bucket) {
			return ErrTarget("bucket")
		}
		if t.Path != "" && !inside(t.Path) || strings.Contains(t.Path, ":") {
			return ErrTarget("path")
		}
	case Rest:
		only.URL = t.URL
		if t.Path != "" || web(t.URL) == nil {
			return ErrTarget("url")
		}
	case Rclone:
		only.Remote = t.Remote
		if !remoteRe.MatchString(t.Remote) {
			return ErrTarget("remote")
		}
		if !inside(t.Path) {
			return ErrTarget("path")
		}
	default:
		return ErrTarget("kind")
	}
	if t != only {
		return ErrTarget("a field of another kind")
	}
	return nil
}

// web is an http(s) address without a user, a query or odd parts.
func web(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil || !plain(s, 1024) || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "#") {
		return nil
	}
	if h := u.Hostname(); !hostRe.MatchString(h) && net.ParseIP(h) == nil {
		return nil
	}
	return u
}

// NeedsKeys says whether a target asks for an ID and a secret.
func (t Target) NeedsKeys() bool { return t.Kind == S3 || t.Kind == B2 }

// AskSSH says in ssh's words why no session with the server starts, "" when
// one does.
func (t Target) AskSSH(ctx context.Context) string {
	r, err := safeexec.Run(ctx, "ssh-probe", safeexec.SSHProbe(t.User, t.Host, t.Port)...)
	if err == nil {
		return ""
	}
	return string(r.Stderr)
}

// Reach asks whether a server of the web answers at all. restic would try for
// a quarter of an hour before it says that it does not.
func (t Target) Reach(ctx context.Context) error {
	addr := ""
	switch t.Kind {
	case B2:
		addr = "api.backblazeb2.com:443"
	case S3, Rest:
		u, err := url.Parse(t.URL)
		if err != nil {
			return &Error{Code: Failed}
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
		}
		addr = net.JoinHostPort(u.Hostname(), port)
	default:
		return nil
	}
	d := net.Dialer{Timeout: reachFor}
	for try := 1; ; try++ {
		c, err := d.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = c.Close()
			return nil
		}
		if ctx.Err() != nil {
			return &Error{Code: Stopped}
		}
		if try == reachTries {
			return &Error{Code: Offline, Detail: err.Error()}
		}
		select { // the network may be about to come up
		case <-ctx.Done():
		case <-time.After(reachPause):
		}
	}
}

const (
	reachFor   = 15 * time.Second
	reachPause = 3 * time.Second
	reachTries = 3
)

// Repository is what restic calls the place. at is where a Disk is mounted.
func (t Target) Repository(at string) (string, error) {
	if err := t.Check(); err != nil {
		return "", err
	}
	switch t.Kind {
	case Folder:
		return t.Path, nil
	case Disk:
		if !filepath.IsAbs(at) {
			return "", errors.New("the disk is not mounted")
		}
		return filepath.Join(at, t.Path), nil
	case SFTP:
		u := url.URL{Scheme: "sftp", User: url.User(t.User), Host: t.Host, Path: "/" + t.Path}
		if strings.Contains(t.Host, ":") {
			u.Host = "[" + t.Host + "]"
		}
		if t.Port != 0 {
			u.Host = net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
		}
		return u.Scheme + "://" + u.User.String() + "@" + u.Host + u.Path, nil // restic wants the path as it is
	case S3:
		return "s3:" + strings.TrimSuffix(t.URL, "/") + "/" + path.Join(t.Bucket, t.Path), nil
	case B2:
		return "b2:" + t.Bucket + ":" + t.Path, nil
	case Rest:
		return "rest:" + strings.TrimSuffix(t.URL, "/") + "/", nil
	default:
		return "rclone:" + t.Remote + ":" + t.Path, nil
	}
}

// Env is what restic needs in its environment for a target. at is where a
// Disk is mounted.
func (t Target) Env(at, password string, k Keys) (map[string]string, error) {
	repo, err := t.Repository(at)
	if err != nil {
		return nil, err
	}
	env := map[string]string{"RESTIC_REPOSITORY": repo, "RESTIC_PASSWORD": password}
	set := func(name, value string) {
		if value != "" {
			env[name] = value
		}
	}
	switch t.Kind {
	case S3:
		set("AWS_ACCESS_KEY_ID", k.ID)
		set("AWS_SECRET_ACCESS_KEY", k.Secret)
		set("AWS_DEFAULT_REGION", t.Region)
	case B2:
		set("B2_ACCOUNT_ID", k.ID)
		set("B2_ACCOUNT_KEY", k.Secret)
	case Rest:
		set("RESTIC_REST_USERNAME", k.ID)
		set("RESTIC_REST_PASSWORD", k.Secret)
	}
	return env, nil
}

// Whose names the server that a target's keys belong to, so that they are
// never sent to another one.
func (t Target) Whose() string {
	switch t.Kind {
	case S3, Rest:
		if u := web(t.URL); u != nil {
			return t.Kind + " " + u.Scheme + "://" + strings.ToLower(u.Host)
		}
	}
	return t.Kind
}
