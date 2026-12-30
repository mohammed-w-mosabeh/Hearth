package safeexec

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

type vcase struct {
	in string
	ok bool
}

func runCases(t *testing.T, v Validator, cases []vcase) {
	t.Helper()
	for _, c := range cases {
		err := v(c.in)
		if c.ok && err != nil {
			t.Errorf("%q: unexpected error %v", c.in, err)
		}
		if !c.ok {
			if err == nil {
				t.Errorf("%q: accepted, want rejection", c.in)
			} else if !errors.Is(err, ErrInvalidArg) {
				t.Errorf("%q: error %v does not wrap ErrInvalidArg", c.in, err)
			}
		}
	}
}

func TestDebPackage(t *testing.T) {
	runCases(t, DebPackage, []vcase{
		{"bash", true}, {"libc6", true}, {"g++", true}, {"libstdc++6", true},
		{"python3.13", true}, {"0ad", true}, {"lib-foo.bar+baz", true},
		{"", false}, {"a", false}, {"-rf", false}, {"--purge", false},
		{"Bash", false}, {"foo bar", false}, {"foo;id", false}, {"foo\n", false},
		{"+foo", false}, {".foo", false}, {"foo_bar", false}, {"foo:amd64", false},
		{"foo\x00", false},
	})
}

func TestUnitName(t *testing.T) {
	runCases(t, UnitName, []vcase{
		{"ssh.service", true}, {"getty@tty1.service", true}, {"getty@.service", true},
		{"dev-sda1.device", true}, {"home.mount", true}, {"user-1000.slice", true},
		{"systemd-fsck@dev-disk-by\\x2duuid-1234.service", true},
		{"hearth-job-backup.timer", true}, {"sys-devices-a:b.device", true},
		{"", false}, {".service", false}, {"-.mount", false}, {"--now", false},
		{"ssh", false}, {"ssh.serv", false}, {"ssh service", false},
		{"a@b@c.service", false}, {"@x.service", false}, {"ssh.service;id", false},
		{"../x.service", false}, {"x/y.service", false}, {"ssh.service\n", false},
		{strings.Repeat("a", 250) + ".service", false},
	})
}

func TestContainerID(t *testing.T) {
	runCases(t, ContainerID, []vcase{
		{"0123456789ab", true}, {strings.Repeat("f", 64), true},
		{"0123456789a", false}, {strings.Repeat("f", 65), false},
		{"0123456789AB", false}, {"nginx", false}, {"-0123456789ab", false},
		{"0123456789ab ", false},
	})
}

func TestPathUnder(t *testing.T) {
	v := PathUnder("/home/u", "/tmp")
	runCases(t, v, []vcase{
		{"/home/u", true}, {"/home/u/x", true}, {"/home/u/a b/c", true}, {"/tmp/x", true},
		{"", false}, {"home/u", false}, {"/home/u/../root", false}, {"/home/u/./x", false},
		{"/home/u/", false}, {"/home/user", false}, {"/home", false}, {"/etc/passwd", false},
		{"//home/u", false}, {"/home/u/x\n", false}, {"/tmp\x00/x", false},
	})
	runCases(t, PathUnder("/"), []vcase{{"/", true}, {"/etc", true}, {"x", false}})

	defer func() {
		if recover() == nil {
			t.Error("PathUnder accepted a relative root")
		}
	}()
	PathUnder("tmp")
}

func TestHTTPURL(t *testing.T) {
	runCases(t, HTTPURL, []vcase{
		{"http://127.0.0.1:8080/auth?t=abc", true}, {"https://example.com", true},
		{"http://localhost:3000/path#frag", true}, {"http://[::1]:9000/", true},
		{"", false}, {"example.com", false}, {"file:///etc/passwd", false},
		{"javascript:alert(1)", false}, {"ftp://x", false}, {"http://", false},
		{"http://user:pw@host/", false}, {"http:opaque", false}, {"-http://x", false},
		{"http://x/ y", false}, {"http://x/\ny", false}, {"http://x\\y", false},
		{"http://:80/", false},
	})
}

func TestLinkURL(t *testing.T) {
	runCases(t, LinkURL, []vcase{
		{"http://127.0.0.1:8080/", true}, {"ssh://nas.local:2222", true}, {"sftp://nas.local/srv", true},
		{"smb://nas.local/media", true}, {"vnc://10.0.0.2:5901", true}, {"rdp://desk.lan", true},
		{"ssh://root@nas.local", false}, {"ssh://-oProxyCommand=x", false}, {"ssh://", false},
		{"file:///etc/passwd", false}, {"javascript:alert(1)", false}, {"data:text/html,x", false},
		{"telnet://nas.local", false}, {"steam://run/1", false}, {"ssh:nas.local", false}, {"ssh://nas local", false},
	})
}

func TestLiteral(t *testing.T) {
	runCases(t, Literal("--user"), []vcase{{"--user", true}, {"--user ", false}, {"--system", false}, {"", false}})
}

func TestGioOpenShape(t *testing.T) {
	v := allowlist["gio-open"].Validate
	if err := v([]string{"open", "http://127.0.0.1:7380/auth?t=ab"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{
		{"open", "file:///etc/passwd"},
		{"open", "http://x", "extra"},
		{"trash", "http://x"},
		{"open"},
	} {
		if v(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestNvidiaSMIShape(t *testing.T) {
	v := allowlist["nvidia-smi"].Validate
	ok := []string{"--query-gpu=pci.bus_id,name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw", "--format=csv,noheader,nounits"}
	if err := v(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{
		{"-r"}, // GPU reset
		{"--query-gpu=name", "--format=csv"},
		{ok[0], ok[1], "-i", "0"},
		{"--gom=COMPUTE", ok[1]},
	} {
		if v(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestExactly(t *testing.T) {
	v := exactly(DebPackage, UnitName)
	if err := v([]string{"bash", "ssh.service"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"bash"}, {"bash", "ssh.service", "x"}, {"ssh.service", "bash"}} {
		if v(args) == nil {
			t.Errorf("%q accepted", args)
		}
	}
}

// Fuzz invariants: whatever a validator accepts must be free of control
// characters and must not look like an option.

func checkAccepted(t *testing.T, s string) {
	t.Helper()
	if strings.HasPrefix(s, "-") {
		t.Fatalf("accepted option-like %q", s)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			t.Fatalf("accepted control char in %q", s)
		}
	}
}

func FuzzDebPackage(f *testing.F) {
	for _, s := range []string{"bash", "g++", "-rf", "foo bar", "libc6\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if DebPackage(s) != nil {
			return
		}
		checkAccepted(t, s)
		if !debPackageRe.MatchString(s) || strings.ContainsAny(s, " /;") {
			t.Fatalf("accepted %q", s)
		}
	})
}

func FuzzUnitName(f *testing.F) {
	for _, s := range []string{"ssh.service", "getty@tty1.service", "-.mount", "a@b@c.service", "x/y.service"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if UnitName(s) != nil {
			return
		}
		checkAccepted(t, s)
		if len(s) > 255 || strings.ContainsAny(s, "/ ") || strings.Count(s, "@") > 1 {
			t.Fatalf("accepted %q", s)
		}
	})
}

func FuzzContainerID(f *testing.F) {
	for _, s := range []string{"0123456789ab", strings.Repeat("a", 64), "nginx"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ContainerID(s) != nil {
			return
		}
		checkAccepted(t, s)
		if len(s) < 12 || len(s) > 64 || strings.Trim(s, "0123456789abcdef") != "" {
			t.Fatalf("accepted %q", s)
		}
	})
}

func FuzzPathUnder(f *testing.F) {
	roots := []string{"/home/u", "/tmp"}
	v := PathUnder(roots...)
	for _, s := range []string{"/home/u/x", "/home/u/../etc", "/home/user", "relative", "/tmp//x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if v(s) != nil {
			return
		}
		checkAccepted(t, s)
		if filepath.Clean(s) != s || !filepath.IsAbs(s) {
			t.Fatalf("accepted unclean %q", s)
		}
		inside := false
		for _, r := range roots {
			if rel, err := filepath.Rel(r, s); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
				inside = true
			}
		}
		if !inside {
			t.Fatalf("accepted %q outside roots", s)
		}
	})
}

func FuzzHTTPURL(f *testing.F) {
	for _, s := range []string{"http://127.0.0.1:1/auth?t=x", "javascript:alert(1)", "http://u:p@h/", "-x", "file:///"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if HTTPURL(s) != nil {
			return
		}
		checkAccepted(t, s)
		lower := strings.ToLower(s)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			t.Fatalf("accepted non-http %q", s)
		}
		if strings.ContainsAny(s, " \\") {
			t.Fatalf("accepted %q", s)
		}
	})
}

func TestJournalShape(t *testing.T) {
	ok := func(extra ...string) []string { return append(append([]string{}, JournalFixedArgs...), extra...) }
	good := [][]string{
		ok("--lines=200", "--unit=cups.service"),
		ok("--lines=1", "--user-unit=syncnotes.service"),
		ok("--lines=1000", "--unit=getty@tty1.service", "--after-cursor=s=8a1b;i=2f;b=3c;m=4d;t=5e;x=6f"),
	}
	for _, a := range good {
		if err := journalArgs(a); err != nil {
			t.Errorf("%q: %v", a, err)
		}
	}
	bad := [][]string{
		ok("--lines=0", "--unit=cups.service"),
		ok("--lines=1001", "--unit=cups.service"),
		ok("--lines=020", "--unit=cups.service"),
		ok("--lines=10", "--unit=-x.service"),
		ok("--lines=10", "--unit=cups"),
		ok("--lines=10", "--identifier=cups.service"),
		ok("--lines=10", "--unit=cups.service", "--after-cursor=s=1;--flush"),
		ok("--lines=10", "--unit=cups.service", "--since=yesterday"),
		ok("--lines=10", "--unit=cups.service", "--after-cursor=s=1", "--merge"),
		ok("--lines=10"),
		append([]string{"--output=export"}, ok("--lines=10", "--unit=cups.service")[1:]...),
		{"--lines=10", "--unit=cups.service"},
	}
	for _, a := range bad {
		if journalArgs(a) == nil {
			t.Errorf("accepted %q", a)
		}
	}
}

func FuzzJournalQueryArgs(f *testing.F) {
	f.Add("--grep=failed", "--unit=cups.service", "--after-cursor=s=8a1b;i=2f")
	f.Add("--since=@1", "--boot=0123456789abcdef0123456789abcdef", "--priority=3")
	f.Add("--file=/etc/passwd", "--root=/", "--directory=/tmp")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		fixed := append(append([]string{}, JournalQueryFixedArgs...), "--lines=10")
		args := append(fixed, a, b, c)
		if journalQueryArgs(args) != nil {
			return
		}
		allowed := []string{"--priority=", "--since=@", "--until=@", "--boot=", "--unit=", "--user-unit=", "--after-cursor=", "--grep="}
		for _, x := range args[len(fixed):] {
			if !slices.ContainsFunc(allowed, func(p string) bool { return strings.HasPrefix(x, p) }) {
				t.Fatalf("accepted %q", x)
			}
			if strings.ContainsAny(x, "\x00\n\r") {
				t.Fatalf("accepted a control character in %q", x)
			}
		}
	})
}

func FuzzJournalArgs(f *testing.F) {
	f.Add("200", "cups.service", "s=8a1b;i=2f")
	f.Fuzz(func(t *testing.T, lines, unit, cursor string) {
		args := append(append([]string{}, JournalFixedArgs...), "--lines="+lines, "--unit="+unit, "--after-cursor="+cursor)
		if journalArgs(args) != nil {
			return
		}
		for _, a := range args[len(JournalFixedArgs):] {
			_, v, _ := strings.Cut(a, "=")
			if strings.HasPrefix(v, "-") || strings.ContainsAny(v, " \t\n/") {
				t.Fatalf("accepted %q", a)
			}
		}
	})
}

func TestDebianSuite(t *testing.T) {
	runCases(t, DebianSuite, []vcase{
		{"trixie", true}, {"sid", true},
		{"", false}, {"-x", false}, {"Trixie", false}, {"trixie-security", false}, {"../x", false}, {"a", false},
	})
}

func TestImageRef(t *testing.T) {
	runCases(t, ImageRef, []vcase{
		{"nginx", true}, {"nginx:1.27-alpine", true}, {"ghcr.io/photos-app/photos-server:v3", true},
		{"localhost:5000/app:dev", true}, {"sha256:" + strings.Repeat("a", 64), true},
		{"", false}, {"-q", false}, {"--input=/etc/shadow", false}, {"Nginx", false}, {"nginx:", false},
		{"a/../b", false}, {"nginx latest", false}, {"nginx\n", false}, {"nginx@sha256:abc", false},
		{"/abs", false}, {"a:b:c", false},
	})
}

func TestTrivyCacheDir(t *testing.T) {
	runCases(t, TrivyCacheDir, []vcase{
		{"--cache-dir=/home/me/.local/share/hearth/trivy", true},
		{"--cache-dir=relative/hearth/trivy", false}, {"--cache-dir=/home/me/../x/hearth/trivy", false},
		{"--cache-dir=/tmp", false}, {"/home/me/.local/share/hearth/trivy", false}, {"--cache-dir=", false},
	})
}

func TestTrivyArgs(t *testing.T) {
	ok := []string{"image", "--quiet", "--scanners=vuln", "--timeout=9m", "--format=template",
		"--template=" + TrivyTemplate, "--cache-dir=/h/.local/share/hearth/trivy", "nginx:latest"}
	if err := allowlist["trivy-image"].Validate(ok); err != nil {
		t.Fatal(err)
	}
	for i, bad := range [][]string{
		append(append([]string{}, ok[:7]...), "--server=http://x"),
		append([]string{"image", "--quiet", "--scanners=vuln,secret"}, ok[3:]...),
		append(append([]string{}, ok...), "extra"),
		append(append([]string{}, ok[:5]...), "--template=@/etc/passwd", ok[6], ok[7]),
	} {
		if allowlist["trivy-image"].Validate(bad) == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func FuzzImageRef(f *testing.F) {
	for _, s := range []string{"nginx:1", "ghcr.io/a/b:v", "-q", "a/../b", "x\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ImageRef(s) != nil {
			return
		}
		checkAccepted(t, s)
		if strings.ContainsAny(s, " =@\\") || strings.Contains(s, "..") {
			t.Fatalf("accepted %q", s)
		}
	})
}

func TestDebPackageArchAndOneOf(t *testing.T) {
	for _, ok := range []string{"vim", "libc6:amd64", "g++", "libstdc++6:i386"} {
		if err := DebPackageArch(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "-vim", "vim:", "vim:AMD64", "vim:amd64:x", "a b", "vim\x00", ":amd64"} {
		if err := DebPackageArch(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	v := OneOf("hold", "unhold")
	if v("hold") != nil || v("unhold") != nil || v("purge") == nil || v("") == nil {
		t.Error("OneOf")
	}
	if Check("apt-mark-hold", "hold", "vim") != nil || Check("apt-mark-hold", "purge", "vim") == nil ||
		Check("apt-mark-hold", "hold", "--option=x") == nil || Check("apt-mark-hold", "hold", "vim", "bash") == nil {
		t.Error("apt-mark-hold spec")
	}
}

func TestToolCommands(t *testing.T) {
	if Check("apropos-all", "-s", "1:8:6", "-l", ".") != nil || Check("apropos-all", "-s", "1:8:6", "-l", "-e") == nil {
		t.Error("apropos-all")
	}
	for _, ok := range []string{"ls", "g++", "python3.13", "x86_64-linux-gnu-gcc"} {
		if err := Check("man-page", "-P", "cat", "--", ok); err != nil {
			t.Errorf("man %q: %v", ok, err)
		}
	}
	for _, bad := range []string{"-H", "--html=x", "a b", "../x", "/etc/passwd", "x;y", "", "ls\n"} {
		if Check("man-page", "-P", "cat", "--", bad) == nil {
			t.Errorf("man %q accepted", bad)
		}
	}
	if Check("man-page", "-P", "sh", "--", "ls") == nil || Check("man-page", "-P", "cat", "ls") == nil {
		t.Error("man pager or -- not fixed")
	}
}

func TestSchedulerCommands(t *testing.T) {
	if Check("calendar-check", "calendar", "--iterations=5", "--", "Mon..Fri 09:30") != nil ||
		Check("calendar-check", "calendar", "--iterations=5", "--", "--help") == nil ||
		Check("calendar-check", "calendar", "--iterations=5", "--", "daily\nx") == nil {
		t.Error("calendar-check")
	}
	if Check("timespan-check", "timespan", "--", "1h 30min") != nil || Check("timespan-check", "timespan", "--", "1h;x") == nil {
		t.Error("timespan-check")
	}
	job := func(args ...string) error {
		return Check("journalctl-job", append(append([]string{}, JobJournalFixedArgs...), args...)...)
	}
	for _, user := range []bool{true, false} {
		if err := job(JobJournalMatches("hearth-job-0a1b2c3d", user)...); err != nil {
			t.Errorf("user %v: %v", user, err)
		}
	}
	uid := "_UID=" + strconv.Itoa(os.Getuid())
	for _, bad := range [][]string{
		{},
		{"--unit=hearth-job-0a1b2c3d.service"},
		{"--user-unit=hearth-job-0a1b2c3d.service"},
		JobJournalMatches("ssh", false),
		JobJournalMatches("hearth-job-0A1B2C3D", true),
		JobJournalMatches("hearth-job-0a1b2c3d", true)[:5],
		append(JobJournalMatches("hearth-job-0a1b2c3d", true), "+", "_UID=0"),
		// Another user's entries, or the system's, as a user job's.
		{"_SYSTEMD_USER_UNIT=hearth-job-0a1b2c3d.service", "_UID=0", "+", "USER_UNIT=hearth-job-0a1b2c3d.service", "_UID=0", "+", "SYSLOG_IDENTIFIER=hearth-job-0a1b2c3d", "_UID=0"},
		// A root job's output without its _UID pin.
		{"_SYSTEMD_UNIT=hearth-job-0a1b2c3d.service", "_UID=0", "+", "UNIT=hearth-job-0a1b2c3d.service", "_PID=1", "+", "SYSLOG_IDENTIFIER=hearth-job-0a1b2c3d"},
		{"_SYSTEMD_USER_UNIT=hearth-job-0a1b2c3d.service", uid, "+", "--directory=/"},
	} {
		if job(bad...) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if Check("journalctl-job", append([]string{"--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE", "--lines=1000"}, JobJournalMatches("hearth-job-0a1b2c3d", true)...)...) == nil {
		t.Error("other fields accepted")
	}
}

func FuzzCalendarExpr(f *testing.F) {
	for _, s := range []string{"daily", "Mon..Fri 09:30", "-x", "a\nb", "*:0/15"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if CalendarExpr(s) != nil {
			return
		}
		if strings.ContainsAny(s, "\n\r\x00%$\"'\\;=[]") || strings.HasPrefix(s, "-") || len(s) > 200 {
			t.Fatalf("accepted %q", s)
		}
	})
}

func FuzzTimeSpan(f *testing.F) {
	for _, s := range []string{"5min", "1h 30min", "x", "-5min"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if TimeSpan(s) != nil {
			return
		}
		if strings.ContainsAny(s, "\n\r\x00%$\"'\\;=[]-") || len(s) > 80 {
			t.Fatalf("accepted %q", s)
		}
	})
}

func FuzzProgramName(f *testing.F) {
	for _, s := range []string{"ls", "g++", "python3.13", "-H", "../x", "a b", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ProgramName(s) != nil {
			return
		}
		if s == "" || len(s) > 128 || strings.HasPrefix(s, "-") || strings.HasPrefix(s, ".") || strings.ContainsAny(s, "/ \t\n\r\x00;$`'\"\\*?") {
			t.Fatalf("accepted %q", s)
		}
	})
}

func FuzzDebPackageArch(f *testing.F) {
	for _, s := range []string{"curl", "libc6:amd64", "a:", ":amd64", "-x", "x:y:z", "x:-y"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if DebPackageArch(s) != nil {
			return
		}
		name, arch, _ := strings.Cut(s, ":")
		if DebPackage(name) != nil || strings.Count(s, ":") > 1 || strings.HasPrefix(arch, "-") || strings.ContainsAny(s, " /\x00\n=") {
			t.Fatalf("accepted %q", s)
		}
	})
}

func TestPipeWire(t *testing.T) {
	for _, ok := range []string{"0.00", "0.75", "1.00", "1.50"} {
		if Volume(ok) != nil {
			t.Errorf("volume %q refused", ok)
		}
	}
	for _, bad := range []string{"1.51", "2.00", "-0.10", "0.5", "1", ".50", "0.500", "1e0"} {
		if Volume(bad) == nil {
			t.Errorf("volume %q accepted", bad)
		}
	}
	for _, bad := range []string{"", "-1", "@DEFAULT_AUDIO_SINK@", "1234567890", "1 2"} {
		if PWNodeID(bad) == nil {
			t.Errorf("node %q accepted", bad)
		}
	}
	if Check("wpctl-set-volume", "set-volume", "59", "0.40") != nil || Check("wpctl-set-volume", "set-volume", "59", "0.40", "--limit") == nil ||
		Check("pw-dump", "--no-colors") != nil || Check("pw-dump") == nil || Check("wpctl-set-mute", "set-mute", "59", "toggle") == nil {
		t.Error("wpctl shapes")
	}
	rec := func(file string) error {
		return Check("pw-record", "--rate", "16000", "--channels", "1", "--format", "s16", file)
	}
	if err := rec("/tmp/hearth-mic-123/r.wav"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"-", "/tmp/r.wav", "/tmp/hearth-mic-1/../r.wav", "/tmp/hearth-mic-1/r.wav\n", "--target=1", "/home/a/r.wav"} {
		if rec(bad) == nil {
			t.Errorf("pw-record %q accepted", bad)
		}
	}
}

func FuzzVolume(f *testing.F) {
	f.Add("0.40")
	f.Fuzz(func(t *testing.T, s string) {
		if Volume(s) == nil {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || v < 0 || v > 1.5 || len(s) != 4 {
				t.Fatalf("accepted %q", s)
			}
		}
	})
}

func FuzzDebianSuite(f *testing.F) {
	for _, s := range []string{"trixie", "sid", "-x", "a/b", "", "Trixie"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if DebianSuite(s) != nil {
			return
		}
		for _, r := range s {
			if r < 'a' || r > 'z' {
				t.Fatalf("accepted %q", s)
			}
		}
		if len(s) < 2 || len(s) > 16 {
			t.Fatalf("accepted %q", s)
		}
	})
}

func TestDiskName(t *testing.T) {
	for _, ok := range []string{"sda", "sdz", "sdaa", "sdabc", "nvme0n1", "nvme12n3"} {
		if err := DiskName(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
		if err := WholeDisk("/dev/" + ok); err != nil {
			t.Errorf("/dev/%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "sda1", "sd", "sdA", "sdabcd", "nvme0", "nvme0n1p1", "nvme0n", "loop0", "sr0", "dm-0", "zram0", "md0",
		"../sda", "sda/", "sda\n", " sda", "-a", "--scan", "sda;id", "/dev/sda"} {
		if DiskName(bad) == nil {
			t.Errorf("DiskName accepted %q", bad)
		}
	}
	for _, bad := range []string{"sda", "/dev/sda1", "/dev/../dev/sda", "/dev//sda", "/dev/sda/", "/etc/shadow", "/dev/mem", "-d", "/dev/nvme0"} {
		if WholeDisk(bad) == nil {
			t.Errorf("WholeDisk accepted %q", bad)
		}
	}
}

func TestSmartctlShapes(t *testing.T) {
	if err := Check("smartctl-read", "-j", "-a", "-n", "standby", "/dev/sda"); err != nil {
		t.Error(err)
	}
	if err := Check("smartctl-test", "-j", "-t", "long", "/dev/nvme0n1"); err != nil {
		t.Error(err)
	}
	for _, a := range [][]string{
		{"-j", "-a", "/dev/sda"},
		{"-j", "-a", "-n", "never", "/dev/sda"},
		{"-j", "-a", "-n", "standby", "/dev/sda1"},
		{"-j", "-a", "-n", "standby", "/dev/sda", "-d", "sat"},
		{"-j", "-a", "-n", "standby", "--scan"},
	} {
		if Check("smartctl-read", a...) == nil {
			t.Errorf("smartctl-read accepted %q", a)
		}
	}
	for _, a := range [][]string{
		{"-j", "-t", "offline", "/dev/sda"},
		{"-j", "-t", "force", "/dev/sda"},
		{"-j", "-X", "/dev/sda"},
		{"-j", "-t", "short", "/dev/mem"},
		{"-j", "-t", "short", "-s", "off", "/dev/sda"},
	} {
		if Check("smartctl-test", a...) == nil {
			t.Errorf("smartctl-test accepted %q", a)
		}
	}
}

// A wrong ID would find nothing and look like a healthy machine.
func TestCoredumpMessageID(t *testing.T) {
	b, err := os.ReadFile("/usr/lib/systemd/catalog/systemd.catalog")
	if err != nil {
		t.Skip("no systemd catalog here")
	}
	if !strings.Contains(string(b), "-- "+coredumpMessageID+"\nSubject: Process @COREDUMP_PID@ (@COREDUMP_COMM@) dumped core") {
		t.Fatal("not systemd's dumped core message ID")
	}
	for id, subject := range map[string]string{SleepEnteredID: "entered", SleepLeftID: "left"} {
		if !strings.Contains(string(b), "-- "+id+"\nSubject: System sleep state @SLEEP@ "+subject) {
			t.Fatalf("not systemd's sleep %s ID", subject)
		}
	}
}

func TestCrashArgs(t *testing.T) {
	if err := Check("journalctl-crashes", CrashArgs(1790000000)...); err != nil {
		t.Fatal(err)
	}
	if err := Check("journalctl-oom", OOMArgs(1790000000)...); err != nil {
		t.Fatal(err)
	}
	good := CrashArgs(1)
	for i, repl := range map[int]string{0: "--flag", len(good) - 2: "--since=yesterday", len(good) - 1: "_UID=0"} {
		bad := append([]string{}, good...)
		bad[i] = repl
		if Check("journalctl-crashes", bad...) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	if Check("journalctl-crashes", append(good, "--output-fields=COREDUMP_ENVIRON")...) == nil {
		t.Error("accepted another field list")
	}
	if err := Check("journalctl-sleep", SleepArgs(1790000000)...); err != nil {
		t.Fatal(err)
	}
	if Check("journalctl-oom", good...) == nil {
		t.Error("the two commands are interchangeable")
	}
	ssh := SSHArgs(1790000000)
	if err := Check("journalctl-ssh", ssh...); err != nil {
		t.Fatal(err)
	}
	if Check("journalctl-ssh", slices.Replace(slices.Clone(ssh), len(ssh)-3, len(ssh)-2, "_UID=1000")...) == nil {
		t.Error("accepted another uid")
	}
}

func FuzzDiskName(f *testing.F) {
	for _, s := range []string{"sda", "nvme0n1", "sda1", "../sda", "-a", "nvme0n1p1", "/dev/sda"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if DiskName(s) != nil {
			return
		}
		if strings.ContainsAny(s, "/.-\x00\n") || baseCheck(s) != nil {
			t.Fatalf("accepted %q", s)
		}
		if WholeDisk("/dev/"+s) != nil {
			t.Fatalf("WholeDisk refused accepted name %q", s)
		}
	})
}

func TestComposeConfigArgs(t *testing.T) {
	v := allowlist["docker-compose-config"].Validate
	head := []string{"compose", "--project-name", "app", "--project-directory", "/home/me/app"}
	tail := []string{"config", "--format", "json"}
	ok := slices.Concat(head, []string{"--file", "/home/me/app/a.yaml", "--file", "/b.yaml"}, tail)
	if err := v(ok); err != nil {
		t.Error(err)
	}
	for name, bad := range map[string][]string{
		"no file":      slices.Concat(head, tail),
		"five files":   slices.Concat(head, slices.Repeat([]string{"--file", "/a"}, 5), tail),
		"up":           slices.Concat(head, []string{"--file", "/a"}, []string{"up", "--format", "json"}),
		"option":       {"compose", "--project-name", "-x", "--project-directory", "/a", "--file", "/a", "config", "--format", "json"},
		"relative":     {"compose", "--project-name", "a", "--project-directory", "a", "--file", "/a", "config", "--format", "json"},
		"unclean file": {"compose", "--project-name", "a", "--project-directory", "/a", "--file", "/a/../b", "config", "--format", "json"},
		"odd flag":     {"compose", "--project-name", "a", "--project-directory", "/a", "--env-file", "/a", "config", "--format", "json"},
		"other":        {"run", "--project-name", "a", "--project-directory", "/a", "--file", "/a", "config", "--format", "json"},
		"nothing":      {},
	} {
		if v(bad) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func FuzzComposeConfigArgs(f *testing.F) {
	f.Add("app", "/a", "/a/b.yaml")
	f.Add("-x", "a", "../b")
	v := allowlist["docker-compose-config"].Validate
	f.Fuzz(func(t *testing.T, project, dir, file string) {
		err := v([]string{"compose", "--project-name", project, "--project-directory", dir, "--file", file, "config", "--format", "json"})
		if err == nil && (project[0] == '-' || dir[0] != '/' || file[0] != '/') {
			t.Fatalf("accepted %q %q %q", project, dir, file)
		}
	})
}

func TestGSettingsShapes(t *testing.T) {
	get, set := allowlist["gsettings-get"].Validate, allowlist["gsettings-set"].Validate
	for _, ok := range [][]string{
		{"get", "org.gnome.desktop.background", "picture-uri"},
		{"get", "org.gnome.desktop.notifications", "show-banners"},
	} {
		if err := get(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, ok := range [][]string{
		{"set", "org.gnome.desktop.background", "picture-uri", "'file:///home/u/Pictures/a%20b.jpg'"},
		{"set", "org.gnome.desktop.background", "picture-uri-dark", "'file:///usr/share/backgrounds/gnome/blobs-d.svg'"},
		{"set", "org.gnome.desktop.notifications", "show-banners", "false"},
	} {
		if err := set(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range [][]string{
		{"set", "org.gnome.desktop.background", "picture-uri"},
		{"get", "org.gnome.desktop.background", "picture-uri", "x"},
		{"set", "org.gnome.desktop.lockdown", "disable-command-line", "false"},
		{"set", "org.gnome.desktop.background", "picture-options", "'none'"},
		{"set", "org.gnome.desktop.notifications", "show-banners", "'false'"},
		{"set", "org.gnome.desktop.background", "picture-uri", "'file:///a.jpg' x"},
		{"set", "org.gnome.desktop.background", "picture-uri", "'file:///a'b.jpg'"},
		{"set", "org.gnome.desktop.background", "picture-uri", `'file:///a\'.jpg'`},
		{"set", "org.gnome.desktop.background", "picture-uri", "'https://example.com/a.jpg'"},
		{"set", "org.gnome.desktop.background", "picture-uri", "file:///a.jpg"},
		{"reset", "org.gnome.desktop.background", "picture-uri"},
		{"get", "org.gnome.desktop.background"},
	} {
		if get(bad) == nil && set(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCalendarPast(t *testing.T) {
	if err := Check("calendar-past", CalendarPastArgs(1762300000, "Mon..Fri 09:00")...); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{
		{"calendar", "--base-time=@1762300000", "--iterations=5000", "--", "daily"},
		{"calendar", "--base-time=yesterday", "--iterations=1000", "--", "daily"},
		{"calendar", "--base-time=@1;x", "--iterations=1000", "--", "daily"},
		{"calendar", "--base-time=@1", "--iterations=1000", "--", "--help"},
		{"calendar", "--base-time=@1", "--iterations=1000", "daily"},
	} {
		if Check("calendar-past", bad...) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
