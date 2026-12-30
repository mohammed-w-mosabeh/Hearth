package restic

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

func TestTargets(t *testing.T) {
	good := map[string]Target{
		"/mnt/big/hearth":                    {Kind: Folder, Path: "/mnt/big/hearth"},
		"/run/media/me/Blue/hearth":          {Kind: Disk, UUID: "AB12-CD34", Path: "hearth"},
		"sftp://me@nas:2222/backup":          {Kind: SFTP, Host: "nas", Port: 2222, User: "me", Path: "backup"},
		"sftp://me@[fd00::1]//srv/backup":    {Kind: SFTP, Host: "fd00::1", User: "me", Path: "/srv/backup"},
		"s3:https://s3.example.org/box/home": {Kind: S3, URL: "https://s3.example.org", Bucket: "box", Path: "home", Region: "eu-1"},
		"b2:box:home/pc":                     {Kind: B2, Bucket: "box", Path: "home/pc"},
		"rest:http://127.0.0.1:8000/me/":     {Kind: Rest, URL: "http://127.0.0.1:8000/me"},
		"rclone:my drive:hearth":             {Kind: Rclone, Remote: "my drive", Path: "hearth"},
	}
	for want, g := range good {
		if got, err := g.Repository("/run/media/me/Blue"); err != nil || got != want {
			t.Errorf("%+v: %q %v, want %q", g, got, err, want)
		}
	}
	for _, bad := range []Target{
		{}, {Kind: "ftp"}, {Kind: Folder, Path: "x"}, {Kind: Folder, Path: "/"}, {Kind: Folder, Path: "/a/../b"}, {Kind: Folder, Path: "/a\nb"}, {Kind: Folder, Path: "/a", Host: "x"},
		{Kind: Disk, UUID: "../x", Path: "a"}, {Kind: Disk, UUID: "AB12-CD34", Path: "../a"}, {Kind: Disk, UUID: "AB12-CD34", Path: "/a"}, {Kind: Disk, UUID: "AB12-CD34"},
		{Kind: SFTP, Host: "-oProxyCommand=x", User: "me", Path: "a"}, {Kind: SFTP, Host: "nas", User: "-x", Path: "a"}, {Kind: SFTP, Host: "nas", User: "me"}, {Kind: SFTP, Host: "nas", User: "me", Path: "a", Port: 70000},
		{Kind: S3, URL: "https://me" + ":pw@s3.example.org", Bucket: "box"}, {Kind: S3, URL: "file:///etc", Bucket: "box"}, {Kind: S3, URL: "https://s3.example.org", Bucket: "a/b"}, {Kind: S3, URL: "https://s3.example.org?x=1", Bucket: "box"},
		{Kind: B2, Bucket: "a:b"}, {Kind: Rest, URL: "http://me" + ":pw@host/"}, {Kind: Rest, URL: "http://host/#x"}, {Kind: Rclone, Remote: "a:b", Path: "x"}, {Kind: Rclone, Remote: "-x", Path: "x"},
	} {
		if bad.Check() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := good["/run/media/me/Blue/hearth"].Repository(""); err == nil {
		t.Error("a disk that is not mounted")
	}
	env, err := good["rest:http://127.0.0.1:8000/me/"].Env("", "pw", Keys{ID: "u", Secret: "s"})
	if err != nil || env["RESTIC_REST_PASSWORD"] != "s" || env["RESTIC_PASSWORD"] != "pw" || strings.Contains(env["RESTIC_REPOSITORY"], "u:s") {
		t.Errorf("%v %v", env, err)
	}
}

// said answers with fixed output.
func said(out, errs string, code int) RunFunc {
	return func(_ context.Context, w io.Writer, _ map[string]string, _ ...string) (safeexec.Result, error) {
		_, _ = io.WriteString(w, out)
		var err error
		if code != 0 {
			err = errors.New("exited")
		}
		return safeexec.Result{ExitCode: code, Stderr: []byte(errs)}, err
	}
}

func TestReasons(t *testing.T) {
	for _, c := range []struct {
		errs string
		code int
		want Code
	}{
		{`{"message_type":"exit_error","code":10,"message":"Fatal: repository does not exist: unable to open config file: stat x/config: no such file or directory"}`, 10, NoRepo},
		{`{"message_type":"exit_error","code":12,"message":"Fatal: wrong password or no key found"}`, 12, Password},
		{"Host key verification failed.\n" + `{"message_type":"exit_error","code":1,"message":"Fatal: unable to open repository"}`, 1, HostKey},
		{"Fatal: unable to open config file: dial tcp 10.0.0.1:443: connect: connection refused", 10, Offline},
		{"write /mnt/x: no space left on device", 1, Full},
		{"already locked by PID 3", 11, Locked},
		{"me@nas: Permission denied (publickey)", 1, Denied},
		{`rclone: exec: "rclone": executable file not found in $PATH`, 1, Missing},
		{"ciphertext verification failed", 1, Damaged},
		{"Fatal: unable to start the sftp session, error: unexpected EOF", 1, Offline},
		{"something new", 1, Failed},
		{"", 1, Failed},
	} {
		err := Repo{Run: said("", c.errs, c.code)}.Open(t.Context())
		if CodeOf(err) != c.want {
			t.Errorf("%q: %v, want %s", c.errs, err, c.want)
		}
	}
	ask := func(context.Context) string { return "Host key verification failed." }
	if err := (Repo{Run: said("", "Fatal: unable to start the sftp session, error: unexpected EOF", 1), SSH: ask}).Open(t.Context()); CodeOf(err) != HostKey {
		t.Error(err)
	}
	r := Repo{Env: map[string]string{"RESTIC_PASSWORD": "hunter22", "AWS_SECRET_ACCESS_KEY": "s3cr3t"}, Run: said("", "cannot use hunter22 with s3cr3t\nopen https://me:pw@host/ failed", 1)}
	if err := r.Open(t.Context()); strings.Contains(err.Error(), "hunter22") || strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "me:pw") {
		t.Error(err)
	}
	seen := 0.0
	sum, _, _, err := (Repo{Run: said(`{"message_type":"status","percent_done":0.5}
{"message_type":"summary","snapshot_id":"x","total_files_processed":3}`, "", 0)}).Backup(t.Context(), "h", "/a", "/b", false, func(s Status) { seen = s.Percent })
	if err != nil || seen != 0.5 || sum.Files != 3 {
		t.Errorf("%v %v %+v", err, seen, sum)
	}
	// A run without a word about its end is no run.
	if _, _, _, err := (Repo{Run: said(`{"message_type":"status","percent_done":1}`, "", 0)}).Backup(t.Context(), "h", "/a", "/b", false, nil); CodeOf(err) != Failed {
		t.Error(err)
	}
	if err := (Repo{Run: said("no errors were found", "", 0)}).Check(t.Context(), 0, 0); CodeOf(err) != Failed {
		t.Errorf("a check that says nothing: %v", err)
	}
	if err := (Repo{Run: said(`{"message_type":"summary","num_errors":2,"broken_packs":null}`, "", 0)}).Check(t.Context(), 1, 2); CodeOf(err) != Damaged {
		t.Error(err)
	}
}

func FuzzLines(f *testing.F) {
	f.Add([]byte("{\"message_type\":\"summary\",\"snapshot_id\":\"x\"}\n\n{\"message_type\":\"error\"}"), 3)
	f.Fuzz(func(t *testing.T, b []byte, cut int) {
		cut = max(0, min(cut, len(b)))
		r := Repo{Env: map[string]string{"RESTIC_PASSWORD": "hunter22"}, Run: func(_ context.Context, w io.Writer, _ map[string]string, _ ...string) (safeexec.Result, error) {
			_, _ = w.Write(b[:cut])
			_, _ = w.Write(b[cut:])
			return safeexec.Result{ExitCode: 1, Stderr: b}, errors.New("x")
		}}
		_, unread, _, err := r.Backup(t.Context(), "h", "/a", "/b", false, nil)
		if err == nil || strings.Contains(err.Error(), "hunter22") || !utf8.ValidString(err.Error()) || len(unread) > maxFiles {
			t.Fatalf("%v %d", err, len(unread))
		}
	})
}

func FuzzTarget(f *testing.F) {
	f.Add("sftp", "nas", "me", "a/b", "https://x", "box")
	f.Add("s3", "", "", "a", "https://x.example", "box")
	f.Fuzz(func(t *testing.T, kind, host, user, path, url, bucket string) {
		for _, g := range []Target{{Kind: kind, Host: host, User: user, Path: path}, {Kind: kind, URL: url, Bucket: bucket, Path: path}, {Kind: kind, URL: url}, {Kind: kind, Bucket: bucket, Path: path}, {Kind: kind, Remote: host, Path: path}, {Kind: kind, UUID: host, Path: path}} {
			repo, err := g.Repository("/mnt")
			if err != nil {
				continue
			}
			if strings.HasPrefix(repo, "-") || strings.ContainsAny(repo, "\x00\n\r") || kind == Disk && !strings.HasPrefix(repo, "/mnt/") {
				t.Fatalf("%+v: %q", g, repo)
			}
		}
	})
}

// TestReal works with the real restic, where it is installed.
// What an NTFS disk said after the power had failed in the middle of a run
// (test/vm/tests/backups.sh): the lock is listed and cannot be removed.
func TestUnlockGhost(t *testing.T) {
	const gone = `remove /media/me/STICK/b/locks/0a9b: no such file or directory`
	for text, want := range map[string]Code{
		gone:                                      "",
		"remove /b/locks/0a: permission denied":   Denied,
		"remove /b/locks/0a: input/output error":  Failed,
		"open /b/keys: no such file or directory": Failed,
	} {
		repo := Repo{Run: said("", `Remove(<lock/0a>) failed`+"\n"+`{"message_type":"exit_error","code":1,"message":"`+text+`"}`, 1)}
		err := repo.Unlock(t.Context())
		if want == "" && err != nil || want != "" && (err == nil || CodeOf(err) != want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestReal(t *testing.T) {
	if _, err := os.Stat("/usr/bin/restic"); err != nil {
		t.Skip("restic is not installed here")
	}
	dir := t.TempDir()
	at := func(n string) string { return filepath.Join(dir, n) }
	write := func(n, c string) {
		if err := errors.Join(os.MkdirAll(filepath.Dir(at(n)), 0o750), os.WriteFile(at(n), []byte(c), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write("home/a file", "one")
	write("home/new\nline", "two")
	write("home/leave [me] out/x", strings.Repeat("x", 100))
	write("home/leave m out", "a pattern must not reach this")
	write("from", at("home")+"\x00")
	write("exclude", at("home")+`/leave \[me\] out`+"\n")
	repo := Repo{Env: map[string]string{"RESTIC_REPOSITORY": at("repo"), "RESTIC_PASSWORD": "correct horse", "RESTIC_CACHE_DIR": at("cache"), "TMPDIR": dir}, Run: safeexec.RunSecret}
	if err := repo.Open(t.Context()); CodeOf(err) != NoRepo {
		t.Fatal(err)
	}
	must(repo.Init(t.Context()))
	if err := repo.Init(t.Context()); CodeOf(err) != Exists {
		t.Error(err)
	}
	must(repo.Open(t.Context()))
	if err := repo.With(map[string]string{"RESTIC_PASSWORD": "wrong"}).Open(t.Context()); CodeOf(err) != Password {
		t.Error(err)
	}
	sum, unread, n, err := repo.Backup(t.Context(), "box", at("from"), at("exclude"), false, nil)
	must(err)
	if sum.Files != 3 || sum.FilesNew != 3 || len(unread)+n != 0 || sum.Added == 0 {
		t.Errorf("%+v %v %d", sum, unread, n)
	}
	write("home/a file", "one and more")
	sum, _, _, err = repo.Backup(t.Context(), "box", at("from"), at("exclude"), false, nil)
	must(err)
	if sum.FilesChanged != 1 || sum.FilesUnchanged != 2 {
		t.Errorf("%+v", sum)
	}
	runs, err := repo.Runs(t.Context(), "box")
	must(err)
	if len(runs) != 2 || runs[1].ID != sum.Snapshot || runs[1].Summary.FilesChanged != 1 {
		t.Errorf("%+v", runs)
	}
	if other, err := repo.Runs(t.Context(), "other"); err != nil || len(other) != 0 {
		t.Errorf("%v %v", other, err)
	}
	must(repo.Unlock(t.Context()))
	must(repo.Check(t.Context(), 0, 0))
	must(repo.Check(t.Context(), 1, 2))
	// Looking into the runs.
	list, more, found, err := repo.List(t.Context(), runs[1].ID, at("home"))
	must(err)
	if len(list) != 3 || more || !found || list[0].Name != "a file" || list[0].Size != 12 || list[0].Type != "file" || list[0].Mode != 0o600 {
		t.Errorf("%+v %v %v", list, more, found)
	}
	if list, _, found, err = repo.List(t.Context(), runs[1].ID, "/nowhere"); err != nil || found || len(list) != 0 {
		t.Errorf("%+v %v %v", list, found, err)
	}
	if list, more, err = repo.Find(t.Context(), "box", "*FILE*"); err != nil || len(list) != 2 || more || list[0].Snapshot != runs[1].ID || list[1].Snapshot != runs[0].ID {
		t.Errorf("the versions of a file: %+v %v", list, err)
	}
	if list, _, err = repo.Find(t.Context(), "box", "line"); err != nil || len(list) != 0 {
		t.Errorf("%+v %v", list, err)
	}
	if list, _, err = repo.Find(t.Context(), "box", "*line"); err != nil || len(list) != 1 || list[0].Snapshot != runs[1].ID {
		t.Errorf("a file that never changed is one version: %+v %v", list, err)
	}
	if b, cut, err := repo.Dump(t.Context(), runs[0].ID, at("home/a file"), 100); err != nil || cut || string(b) != "one" {
		t.Errorf("%q %v %v", b, cut, err)
	}
	if b, cut, err := repo.Dump(t.Context(), runs[1].ID, at("home/a file"), 5); err != nil || !cut || string(b) != "one a" {
		t.Errorf("%q %v %v", b, cut, err)
	}
	if _, _, err := repo.Dump(t.Context(), runs[1].ID, at("home/none"), 5); err == nil {
		t.Error("a file that is not there")
	}
	write("include", at("home/a file")+"\n")
	done, bad, n, err := repo.Restore(t.Context(), runs[0].ID, at("some"), at("include"), nil)
	must(err)
	if b, _ := os.ReadFile(filepath.Join(at("some"), at("home/a file"))); string(b) != "one" || done.Files != 1 || len(bad)+n != 0 { // #nosec G304 -- a file this test made
		t.Errorf("%q %+v %v", b, done, bad)
	}
	if done, _, _, err = repo.Restore(t.Context(), runs[1].ID, at("all"), "", nil); err != nil || done.Files < 3 {
		t.Errorf("%+v %v", done, err)
	}
	must(repo.Forget(t.Context(), "box", Keep{Daily: 1}))
	if runs, err = repo.Runs(t.Context(), "box"); err != nil || len(runs) != 1 {
		t.Errorf("%d runs %v", len(runs), err)
	}
	if size, err := repo.Size(t.Context()); err != nil || size == 0 {
		t.Errorf("%d %v", size, err)
	}
	// Damage: a check of the data must find it, whatever the structure says.
	packs, _ := filepath.Glob(at("repo/data/*/*"))
	must(os.Rename(packs[0], at("pack")))
	if err := repo.Check(t.Context(), 0, 0); CodeOf(err) != Damaged {
		t.Errorf("a missing pack was not seen: %v", err)
	}
	must(os.Rename(at("pack"), packs[0]))
	for _, p := range packs {
		must(os.Chmod(p, 0o600))
		b, err := os.ReadFile(p) // #nosec G304 -- a file this test made
		must(err)
		b[len(b)/3] ^= 0xff
		must(os.WriteFile(p, b, 0o600)) // #nosec G703 -- a file of this test
	}
	if _, bad, n, err := repo.Restore(t.Context(), sum.Snapshot, at("broken"), "", nil); err == nil || n == 0 || len(bad) == 0 {
		t.Errorf("%v %v %v", bad, n, err)
	}
	if err := repo.With(map[string]string{"RESTIC_PASSWORD": "wrong"}).Check(t.Context(), 0, 0); CodeOf(err) != Password {
		t.Errorf("a wrong password is not damage: %v", err)
	}
	err = repo.Check(t.Context(), 1, 1)
	var e *Error
	if !errors.As(err, &e) || e.Code != Damaged || len(e.Packs) == 0 {
		t.Fatalf("damage was not seen: %v", err)
	}
	// Which files, then the repair: what the machine still has is stored again.
	if lost, err := repo.Lost(t.Context(), e.Packs, 100); err != nil || !slices.ContainsFunc(lost, func(l Lost) bool { return l.Path == at("home/a file") && l.Run.Equal(runs[0].Time) }) {
		t.Errorf("%+v %v", lost, err)
	}
	must(repo.Repair(t.Context(), e.Packs))
	if _, _, n, err := repo.Backup(t.Context(), "box", at("from"), at("exclude"), false, nil); err != nil || n != 0 {
		t.Errorf("%d %v", n, err)
	}
	must(repo.RepairRuns(t.Context()))
	must(repo.Check(t.Context(), 1, 1))
}

func TestReach(t *testing.T) {
	t.Parallel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := Target{Kind: Rest, URL: "http://" + l.Addr().String() + "/x/"}
	if err := at.Reach(t.Context()); err != nil {
		t.Error(err)
	}
	_ = l.Close()
	if err := at.Reach(t.Context()); CodeOf(err) != Offline {
		t.Error(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := at.Reach(ctx); CodeOf(err) != Stopped {
		t.Error(err)
	}
	if err := (Target{Kind: Folder, Path: "/x"}).Reach(ctx); err != nil {
		t.Error(err)
	}
}
