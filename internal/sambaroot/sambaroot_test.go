package sambaroot

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/loose"
)

// As smbstatus of Samba 4.22 prints it, shortened.
const statusJSON = `{"timestamp":"x","version":"4.22.11-Debian","smb_conf":"/etc/samba/smb.conf",
"sessions":{"2":{"session_id":"2","server_id":{"pid":"10"},"uid":1000,"gid":1000,"username":"sam","groupname":"sam","remote_machine":"192.168.1.7","hostname":"ipv4:192.168.1.7:5000","session_dialect":"SMB3_11","encryption":{"cipher":"AES-128-GCM","degree":"partial"}},
 "1":{"session_id":"1","username":7,"remote_machine":"<img src=x>","encryption":null}},
"tcons":{"9":{"service":"films","session_id":"2","machine":"192.168.1.7"},"8":{"service":"IPC$","session_id":"2"},"7":{"service":"films","session_id":"2"}},
"open_files":{"/home/sam/Films/a.mkv":{"service_path":"/home/sam/Films","filename":"a.mkv","opens":{"1":{"access_mask":{"READ_DATA":true,"WRITE_DATA":false}},"2":{"access_mask":{"WRITE_DATA":true}}}},"b":[]}}`

func empty() *Status {
	return &Status{Sessions: []Session{}, Files: []File{}, Accounts: []string{}, Shares: []Share{}, Missed: []string{}}
}

func TestParse(t *testing.T) {
	st := empty()
	if err := parseStatus([]byte(statusJSON), st); err != nil {
		t.Fatal(err)
	}
	if len(st.Sessions) != 2 || st.Sessions[0].User != "" || st.Sessions[0].Machine != "<img src=x>" {
		t.Errorf("%+v", st.Sessions)
	}
	if s := st.Sessions[1]; s.User != "sam" || !s.Encrypted || s.Dialect != "SMB3_11" || !slices.Equal(s.Shares, []string{"films"}) {
		t.Errorf("%+v", s)
	}
	if len(st.Files) != 2 || st.Files[0] != (File{"/home/sam/Films", "a.mkv", true}) {
		t.Errorf("%+v", st.Files)
	}
	for _, bad := range []string{"", "[]", "{}", "Samba version 4\n"} {
		if parseStatus([]byte(bad), empty()) == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	names, sids := parseAccounts("---\nUnix username:        sam\nUser SID:             S-1-5-21-1-2-3-1000\n---\nUnix username:        lisa\nUser SID:   odd\n---\nUnix username:        BAD NAME\nUser SID:             S-1-5-21-1-2-3-9\n")
	if !slices.Equal(names, []string{"lisa", "sam"}) || len(sids) != 1 || sids["S-1-5-21-1-2-3-1000"] != "sam" {
		t.Error(names, sids)
	}
}

func TestUserShares(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// As Samba 4.22 writes them.
	put("films", "#VERSION 2\npath=/home/sam/Films\ncomment=a=b\nusershare_acl=S-1-5-21-1-2-3-1000:F,S-1-1-0:R,S-1-5-21-9:D,odd:X,\nguest_ok=y\nsharename=Films\n")
	put("two", "path=/x\nsharename=another\n")
	put(":tmp1234", "half")
	sids := map[string]string{"S-1-5-21-1-2-3-1000": "sam"}
	got, whole := userShares(dir, sids)
	if !whole || len(got) != 2 || got[0].Name != "Films" || got[0].Path != "/home/sam/Films" || !got[0].Guest || got[1].Name != "two" || got[1].Guest || got[1].UID != int64(os.Getuid()) {
		t.Fatalf("%v %+v", whole, got)
	}
	if want := []Access{{"sam", "full"}, {"Everyone", "read"}, {"S-1-5-21-9", "none"}, {"odd", "full"}}; !slices.Equal(got[0].Who, want) {
		t.Errorf("%+v", got[0].Who)
	}
	// A link, a pipe and a file that is too long are not read, and said.
	put("long", strings.Repeat("x", maxShareFile+1))
	if err := os.Symlink("films", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, whole = userShares(dir, sids); whole || len(got) != 2 {
		t.Errorf("%v %+v", whole, got)
	}
	if got, whole = userShares(filepath.Join(dir, "none"), sids); !whole || got == nil || len(got) != 0 {
		t.Error("no folder is no share")
	}
}

func TestQuestions(t *testing.T) {
	for _, q := range []string{"", "x\n", `{"op":"password","user":"sam","password":"long enough","path":"/x"}` + "\n"} {
		if Serve(strings.NewReader(q), &bytes.Buffer{}) == nil {
			t.Errorf("%q was taken", q)
		}
	}
	for q, want := range map[string]string{
		`{"op":"shell"}`:               "bad_question",
		`{"op":"status","user":"sam"}`: "bad_question",
		`{"op":"password","user":"root","password":"long enough"}`:   "bad_user",
		`{"op":"password","user":"-a","password":"long enough"}`:     "bad_user",
		`{"op":"password","user":"sam","password":"short"}`:          "bad_password",
		`{"op":"password","user":"sam","password":"two\nlines yes"}`: "bad_password",
	} {
		var out bytes.Buffer
		if err := Serve(strings.NewReader(q+"\n"), &out); err != nil {
			t.Errorf("%s: %v", q, err)
			continue
		}
		var r Reply
		if json.Unmarshal(out.Bytes(), &r) != nil || r.Error != want || strings.Contains(out.String(), "long") {
			t.Errorf("%s: %s", q, out.String())
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(statusJSON)
	f.Add("path=/x\nusershare_acl=S-1-1-0:F,\n")
	f.Add("Unix username: a\nUser SID: S-1-5-21-1\n")
	f.Fuzz(func(t *testing.T, s string) {
		st := empty()
		_ = parseStatus([]byte(s), st)
		if len(st.Sessions) > maxSessions || len(st.Files) > maxFiles {
			t.Fatal("too much")
		}
		for _, x := range st.Sessions {
			if len(x.Machine) > loose.MaxText || !utf8.ValidString(x.Machine) || x.Shares == nil {
				t.Fatalf("%+v", x)
			}
		}
		names, sids := parseAccounts(s)
		if len(names) > maxShares {
			t.Fatal("too many")
		}
		if x := parseShare(s, sids); len(x.Path) > loose.MaxText || !utf8.ValidString(x.Path) || !utf8.ValidString(x.Name) || len(x.Who) > 100 {
			t.Fatalf("%+v", x)
		}
	})
}
