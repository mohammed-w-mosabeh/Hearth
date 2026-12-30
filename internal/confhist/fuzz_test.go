package confhist

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func FuzzReadConffiles(f *testing.F) {
	f.Add("Package: a\nStatus: install ok installed\nVersion: 1\nConffiles:\n /etc/x 0cc175b9c0f1b6a831c399e269772661\n\n")
	f.Fuzz(func(t *testing.T, s string) {
		m, _ := ReadConffiles(strings.NewReader(s))
		for p, c := range m {
			if p == "" || p != c.Path || (c.MD5 != "" && len(c.MD5) != 32) {
				t.Fatalf("%q %+v", p, c)
			}
		}
	})
}

func FuzzSessions(f *testing.F) {
	f.Add(`{"__REALTIME_TIMESTAMP":"1","_PID":"5","MESSAGE":"pam_unix(sudo:session): session opened for user root(uid=0) by mo(uid=1000)"}`)
	f.Fuzz(func(t *testing.T, s string) {
		for _, x := range ParseSessions([]byte(s), time.Now()) {
			if x.UID < 0 {
				t.Fatalf("%+v", x)
			}
		}
	})
}

// FuzzMaskLine: a value set under a secret's name is never shown, and what
// is shown is printable.
func FuzzMaskLine(f *testing.F) {
	f.Add("admin_password = ", "app.conf")
	f.Add("# token: ", "pam.d/x")
	f.Add("requirepass ", "redis/redis.conf")
	f.Fuzz(func(t *testing.T, before, path string) {
		const value = "Zq7Planted"
		if strings.Contains(before, "\n") || strings.Contains(before, value) || len(before) > 300 {
			return
		}
		for _, name := range []string{"db_password=", "API_TOKEN: ", "client_secret = "} {
			if got, masked := maskLine(path, before+" "+name+value); !masked || strings.Contains(got, value) {
				t.Fatalf("%q in %q shows as %q", before+" "+name, path, got)
			}
		}
		got, _ := maskLine(path, before)
		if !utf8.ValidString(got) || strings.ContainsFunc(got, isControl) {
			t.Fatalf("%q", got)
		}
	})
}

// FuzzHoldsSecret: whatever stands around a key, the content is not kept.
func FuzzHoldsSecret(f *testing.F) {
	f.Add("a\n", "\nb")
	f.Fuzz(func(t *testing.T, before, after string) {
		for _, key := range []string{"-----BEGIN OPENSSH PRIVATE KEY-----", "\npsk=correcthorse\n"} {
			if !holdsSecret([]byte(before + key + after)) {
				t.Fatalf("%q", before+key+after)
			}
		}
	})
}

func FuzzACL(f *testing.F) {
	b := binary.LittleEndian.AppendUint32(nil, 2)
	f.Add(append(b, 2, 0, 6, 0, 0xe8, 3, 0, 0))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 400 {
			return
		}
		if n := len(aclText(b, "")); n > len(b)/8 {
			t.Fatalf("%d entries in %d bytes", n, len(b))
		}
	})
}

// FuzzWaiting: a file never waits for itself or for nothing.
func FuzzWaiting(f *testing.F) {
	f.Add("a.dpkg-dist")
	f.Add("d/.dpkg-old")
	f.Fuzz(func(t *testing.T, p string) {
		if w := waitingFor(p); w != "" && (w == p || strings.HasSuffix(w, "/") || !strings.HasPrefix(p, w)) {
			t.Fatalf("%q waits for %q", p, w)
		}
	})
}
