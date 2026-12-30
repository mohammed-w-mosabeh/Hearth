package restic

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/secret"
)

// Code says in one word why restic failed, for the page to explain.
type Code string

// Codes.
const (
	NoRepo   Code = "no_repo"  // nothing is there yet
	Exists   Code = "exists"   // a repository is there already
	Locked   Code = "locked"   // another program works on it
	Password Code = "password" // the password does not open it
	Partial  Code = "partial"  // some files could not be read
	Full     Code = "full"     // no space left at the target
	HostKey  Code = "host_key" // ssh does not know the server
	Denied   Code = "denied"   // the server or the disk refused
	Offline  Code = "offline"  // the server did not answer
	Damaged  Code = "damaged"  // the stored data is not what was stored
	Missing  Code = "missing"  // restic or rclone is not installed
	Stopped  Code = "stopped"
	Failed   Code = "failed"
)

// Error is a failure of restic. Detail is restic's own text, without secrets.
type Error struct {
	Code   Code
	Detail string
	Packs  []string // Damaged: the packs it is about, if restic named them
}

func (e *Error) Error() string { return "restic: " + string(e.Code) + ": " + e.Detail }

// CodeOf is an error's code, Failed when it has none.
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return Failed
}

const (
	maxLine   = 4 << 20 // a line of restic's output
	maxDetail = 600
	maxFiles  = 50 // files that could not be read, by name
)

// RunFunc is safeexec.RunSecret.
type RunFunc func(ctx context.Context, w io.Writer, env map[string]string, args ...string) (safeexec.Result, error)

// Repo is a repository.
type Repo struct {
	Env map[string]string
	Run RunFunc
	// SSH asks ssh why no session starts. restic passes on what ssh says only
	// when it comes in time, so without it the reason would be luck.
	SSH func(ctx context.Context) string
}

// lines hands complete lines on. A line that is too long is dropped whole.
type lines struct {
	buf  []byte
	skip bool
	do   func([]byte)
}

func (l *lines) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		part := p
		if i >= 0 {
			part = p[:i]
		}
		if !l.skip && len(l.buf)+len(part) > maxLine {
			l.skip, l.buf = true, nil
		}
		if !l.skip {
			l.buf = append(l.buf, part...)
		}
		if i < 0 {
			break
		}
		l.end()
		p = p[i+1:]
	}
	return n, nil
}

func (l *lines) end() {
	if !l.skip && len(bytes.TrimSpace(l.buf)) > 0 {
		l.do(l.buf)
	}
	l.buf, l.skip = l.buf[:0], false
}

// message is one of restic's own: status, summary, error, exit_error.
type message struct {
	Type string `json:"message_type"`
	// exit_error
	Code    int    `json:"code"`
	Message string `json:"message"`
	// error
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	Item string `json:"item"`
	Status
	Summary
	// The structure's check.
	NumErrors   int      `json:"num_errors"`
	BrokenPacks []string `json:"broken_packs"`
	// Restored files.
	FilesRestored int64 `json:"files_restored"`
	BytesRestored int64 `json:"bytes_restored"`
}

// Status is how far a run is.
type Status struct {
	Percent    float64  `json:"percent_done"`
	TotalFiles int64    `json:"total_files"`
	FilesDone  int64    `json:"files_done"`
	TotalBytes int64    `json:"total_bytes"`
	BytesDone  int64    `json:"bytes_done"`
	Left       int64    `json:"seconds_remaining"`
	Current    []string `json:"current_files"`
}

// Summary is what a run did.
type Summary struct {
	FilesNew       int64  `json:"files_new"`
	FilesChanged   int64  `json:"files_changed"`
	FilesUnchanged int64  `json:"files_unmodified"`
	Added          int64  `json:"data_added_packed"`
	Files          int64  `json:"total_files_processed"`
	Bytes          int64  `json:"total_bytes_processed"`
	Snapshot       string `json:"snapshot_id"`
}

// Unread is a file a run could not read.
type Unread struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// clean removes what no page and no log may show: the values given to restic
// and addresses with a user in them.
func (r Repo) clean(s string) string {
	for k, v := range r.Env {
		if len(v) >= 4 && (strings.Contains(k, "PASSWORD") || strings.Contains(k, "SECRET") || strings.Contains(k, "KEY") || strings.HasSuffix(k, "ACCOUNT_ID")) {
			s = strings.ReplaceAll(s, v, secret.Mask)
		}
	}
	out := strings.Split(strings.TrimSpace(strings.ToValidUTF8(s, "?")), "\n")
	for i, l := range out {
		if secret.Value(l) {
			out[i] = secret.Mask
		}
	}
	s = strings.Join(out, "\n")
	if len(s) > maxDetail {
		s = strings.ToValidUTF8(s[:maxDetail], "") + "…"
	}
	return s
}

// signs are texts of restic, ssh, the kernel and servers that say why.
var signs = []struct {
	text string
	code Code
}{
	{"host key verification failed", HostKey}, {"remote host identification has changed", HostKey},
	{"no space left on device", Full}, {"disk quota exceeded", Full}, {"insufficient storage", Full}, {"507 ", Full}, {"quota", Full},
	{"config file already exists", Exists}, {"repository master key and config already initialized", Exists},
	{"wrong password or no key found", Password},
	{"already locked", Locked},
	{"permission denied", Denied}, {"read-only file system", Denied}, {"access denied", Denied}, {"accessdenied", Denied}, {"invalidaccesskeyid", Denied}, {"signaturedoesnotmatch", Denied}, {"unauthorized", Denied}, {"401 ", Denied}, {"403 ", Denied}, {"forbidden", Denied},
	{"connection refused", Offline}, {"no such host", Offline}, {"could not resolve", Offline}, {"timed out", Offline}, {"timeout", Offline}, {"no route to host", Offline}, {"network is unreachable", Offline}, {"connection reset", Offline}, {"connection closed", Offline},
	// Last, since restic says this whatever kept it from the repository.
	{"unable to open config file", NoRepo}, {"repository does not exist", NoRepo},
	{"ciphertext verification failed", Damaged}, {"does not match id", Damaged}, {"hash mismatch", Damaged}, {"pack id does not match", Damaged}, {"unexpected eof", Damaged}, {"repository contains errors", Damaged},
}

// reason turns restic's end into an Error.
func (r Repo) reason(ctx context.Context, res safeexec.Result, last string, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return &Error{Code: Stopped}
	}
	if errors.Is(err, safeexec.ErrBinary) {
		return &Error{Code: Missing, Detail: "restic is not installed"}
	}
	text := strings.TrimSpace(last + "\n" + string(res.Stderr))
	session := strings.Contains(text, "unable to start the sftp session")
	if session && r.SSH != nil {
		text = strings.TrimSpace(text + "\n" + r.SSH(ctx))
	}
	e := &Error{Code: Failed, Detail: r.clean(cmp.Or(text, "restic ended without a word"))}
	low := strings.ToLower(text)
	if strings.Contains(low, "rclone") && strings.Contains(low, "executable file not found") {
		return &Error{Code: Missing, Detail: "rclone is not installed"}
	}
	for _, s := range signs {
		if strings.Contains(low, s.text) {
			e.Code = s.code
			break
		}
	}
	// Nothing was read, so nothing can be damaged or missing.
	if session && (e.Code == Failed || e.Code == Damaged || e.Code == NoRepo) {
		e.Code = Offline
	}
	switch res.ExitCode {
	case 3:
		e.Code = Partial
	case 10:
		// A server that does not answer looks the same to restic.
		if e.Code != Offline && e.Code != Denied && e.Code != HostKey {
			e.Code = NoRepo
		}
	case 11:
		e.Code = Locked
	case 12:
		e.Code = Password
	}
	return e
}

// call runs restic; each message goes to do, and other output is returned.
func (r Repo) call(ctx context.Context, do func(message), args []string) error {
	last := ""
	out := &lines{do: func(b []byte) {
		var m message
		if json.Unmarshal(b, &m) != nil {
			return
		}
		if m.Type == "exit_error" {
			last = m.Message
		}
		if do != nil {
			do(m)
		}
	}}
	res, err := r.Run(ctx, out, r.Env, args...)
	out.end()
	for _, l := range bytes.Split(res.Stderr, []byte("\n")) { // with --json errors come here
		var m message
		if json.Unmarshal(l, &m) != nil {
			continue
		}
		if m.Type == "exit_error" {
			last = m.Message
		} else if do != nil {
			do(m)
		}
	}
	return r.reason(ctx, res, last, err)
}

// With is the repository with more in its environment.
func (r Repo) With(more map[string]string) Repo {
	env := maps.Clone(r.Env)
	maps.Copy(env, more)
	return Repo{Env: env, Run: r.Run}
}

// Init makes the repository.
func (r Repo) Init(ctx context.Context) error { return r.call(ctx, nil, safeexec.ResticInit()) }

// Open checks that the repository is there and the password opens it.
func (r Repo) Open(ctx context.Context) error { return r.call(ctx, nil, safeexec.ResticConfig()) }

// Unlock removes locks that no running program holds. One that is gone when
// its turn comes is no failure. A disk that lost power in the middle of a run
// can also list a lock and then say that it is not there: that one stays, and
// only what needs the repository for itself is refused, by restic.
func (r Repo) Unlock(ctx context.Context) error {
	err := r.call(ctx, nil, safeexec.ResticUnlock())
	var e *Error
	if errors.As(err, &e) && e.Code == Failed && strings.HasPrefix(e.Detail, "remove ") && strings.Contains(e.Detail, "/locks/") && strings.Contains(e.Detail, "no such file or directory") {
		return nil
	}
	return err
}

// Backup saves the paths in the file from. A Partial error comes with a
// summary: the run is there, without some files.
func (r Repo) Backup(ctx context.Context, host, from, exclude string, afresh bool, progress func(Status)) (sum Summary, unread []Unread, count int, err error) {
	healed := false // files whose data was lost at the target are stored again
	err = r.call(ctx, func(m message) {
		switch m.Type {
		case "status":
			if progress != nil {
				progress(m.Status)
			}
		case "summary":
			sum = m.Summary
		case "error":
			if strings.Contains(m.Error.Message, "storing the file again") {
				healed = true
				return
			}
			count++
			if len(unread) < maxFiles {
				unread = append(unread, Unread{Path: m.Item, Why: r.clean(m.Error.Message)})
			}
		}
	}, safeexec.ResticBackup(host, from, exclude, afresh))
	if healed && count == 0 && CodeOf(err) == Partial && sum.Snapshot != "" {
		err = nil // restic counts them as errors
	}
	if err == nil && sum.Snapshot == "" {
		err = &Error{Code: Failed, Detail: "restic did not say that the run was stored"}
	}
	return sum, unread, count, err
}

// Forget deletes runs beyond the ones to keep, and the data only they used.
func (r Repo) Forget(ctx context.Context, host string, k Keep) error {
	return r.call(ctx, nil, safeexec.ResticForget(host, k.Daily, k.Weekly, k.Monthly))
}

// Keep is how many runs stay.
type Keep struct {
	Daily   int `json:"daily"`
	Weekly  int `json:"weekly"`
	Monthly int `json:"monthly"`
}

var packRe = lazyre.New(`\bpack ([0-9a-f]{64})\b`)

func note(l *[]string, id string) {
	if len(*l) < 50 && !slices.Contains(*l, id) && packIDRe.MatchString(id) {
		*l = append(*l, id)
	}
}

var packIDRe = lazyre.New(`^[0-9a-f]{64}$`)

// Check checks the structure, and slice n of t of the data when t is not 0.
func (r Repo) Check(ctx context.Context, n, t int) error {
	bad, seen := 0, false
	var packs []string
	var detail []string
	err := r.call(ctx, func(m message) {
		switch m.Type {
		case "summary":
			seen = true
			bad = max(m.NumErrors, len(m.BrokenPacks))
			for _, p := range m.BrokenPacks {
				note(&packs, p)
			}
		case "error":
			text := cmp.Or(m.Error.Message, m.Message)
			for _, p := range packRe.FindAllStringSubmatch(text, -1) {
				note(&packs, p[1])
			}
			if text != "" && len(detail) < 5 {
				detail = append(detail, r.clean(text))
			}
		}
	}, safeexec.ResticCheck(n, t))
	switch CodeOf(err) {
	case Locked, Offline, Denied, Password, NoRepo, HostKey, Missing, Stopped:
		return err // it could not look; restic counts that as an error too
	}
	if bad > 0 {
		return &Error{Code: Damaged, Detail: strings.Join(detail, "\n"), Packs: packs}
	}
	if err == nil && !seen {
		return &Error{Code: Failed, Detail: "restic did not say what the check found"}
	}
	return err
}

// Snapshot is a run in the repository.
type Snapshot struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Paths   []string  `json:"paths"`
	Host    string    `json:"hostname"`
	Summary Summary   `json:"summary"`
}

// collect decodes one JSON value that restic prints.
func (r Repo) collect(ctx context.Context, most int, v any, args []string) error {
	var buf bytes.Buffer
	res, err := r.Run(ctx, limited{&buf, most}, r.Env, args...)
	if err := r.reason(ctx, res, exitMessage(res.Stderr), err); err != nil {
		return err
	}
	if err := json.Unmarshal(buf.Bytes(), v); err != nil {
		return &Error{Code: Failed, Detail: "restic's answer could not be read"}
	}
	return nil
}

type limited struct {
	buf  *bytes.Buffer
	most int
}

func (l limited) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.most {
		return 0, errors.New("the answer is too large")
	}
	return l.buf.Write(p)
}

// Runs lists Hearth's runs of this machine, oldest first.
func (r Repo) Runs(ctx context.Context, host string) (all []Snapshot, err error) {
	return all, r.collect(ctx, 16<<20, &all, safeexec.ResticRuns(host))
}

// Size is what the repository holds, in bytes on its disk.
func (r Repo) Size(ctx context.Context) (int64, error) {
	var v struct {
		Size int64 `json:"total_size"`
	}
	return v.Size, r.collect(ctx, 1<<20, &v, safeexec.ResticStats())
}
