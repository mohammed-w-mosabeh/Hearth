package secret

import (
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	for in, want := range map[string]string{ // #nosec G101 -- made up
		"password=hunter2 user=bob":                                               "password=******** user=bob",
		`{"api_key": "abc def", "n": 1}`:                                          `{"api_key": ********, "n": 1}`,
		"db postgres://me:pw@db/x up":                                             "db postgres://********@db/x up",
		"Authorization: Bearer abcdefgh.ijkl":                                     "Authorization: ******** ********",
		"sent bearer abcdefgh.ijkl to it":                                         "sent bearer ******** to it",
		"mysqldump --password hunter2 db":                                         "mysqldump --password ******** db",
		"GET /x?token=abc123&page=2":                                              "GET /x?token=********&page=2",
		"DATABASE_URL=sqlite.db":                                                  "DATABASE_URL=********",
		"cloned with ghp_abcdefghij0123456789":                                    "cloned with ********",
		"got AbCdEfGhIjKlMnOpQrStUvWxYz0123456789":                                "got ********",
		"Started nginx.service - A web server.":                                   "Started nginx.service - A web server.",
		"pam: authentication failure; uid=0":                                      "pam: authentication failure; uid=0",
		"/usr/lib/x86_64-linux-gnu/libc.so.6 is there":                            "/usr/lib/x86_64-linux-gnu/libc.so.6 is there",
		"sha256:4c25275446ca371766b8b093c696782eabce06263fccacb8d5d813b3dc44b308": "sha256:4c25275446ca371766b8b093c696782eabce06263fccacb8d5d813b3dc44b308",
	} {
		if got := Text(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	pem := "-----BEGIN OPENSSH PRIVATE KEY-----\n" + strings.Repeat("b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAA", 2) + "\n-----END"
	if got := Text(pem); strings.Contains(got, "b3Bl") {
		t.Errorf("a key file: %s", got)
	}
}

func FuzzText(f *testing.F) {
	f.Add("a password=", "hunter2abc", " end")
	f.Fuzz(func(t *testing.T, before, value, after string) {
		if len(value) < 8 || strings.ContainsAny(value, " \t\r\n\v\f\"',;&") || strings.TrimSpace(value) != value {
			return
		}
		for _, r := range value {
			if r < '!' || r > '~' {
				return
			}
		}
		// Whatever stands around it, the mask stands where the whole value of
		// a named secret was. (The same letters may stand again in after.)
		if got := Text("x api_token=" + value + " " + after); !strings.HasPrefix(got, "x api_token="+Mask+" ") {
			t.Errorf("%q kept in %q", value, got)
		}
		_ = Text(before)
	})
}
