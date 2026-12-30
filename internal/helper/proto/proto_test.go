package proto

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

const id = "0b1c2d3e-4f50-4a6b-8c7d-8e9fa0b1c2d3"

func TestParseRequest(t *testing.T) {
	for _, tc := range []struct {
		name, line, code, wantID string
	}{
		{"valid", `{"v":1,"id":"` + id + `","cmd":"Ping","args":{}}`, "", id},
		{"valid without args", `{"v":1,"id":"` + id + `","cmd":"Ping"}`, "", id},
		{"unknown envelope field", `{"v":1,"id":"` + id + `","cmd":"Ping","sh":"rm -rf /"}`, CodeUnknownField, id},
		{"malformed", `{"v":1,`, CodeMalformed, ""},
		{"not an object", `"Ping"`, CodeBadArgs, ""},
		{"two values", `{"v":1,"id":"` + id + `","cmd":"Ping"} {}`, CodeMalformed, ""},
		{"not UTF-8", "{\"v\":1,\"id\":\"" + id + "\",\"cmd\":\"P\xffing\"}", CodeMalformed, id},
		{"wrong version", `{"v":2,"id":"` + id + `","cmd":"Ping"}`, CodeBadVersion, id},
		{"missing version", `{"id":"` + id + `","cmd":"Ping"}`, CodeBadVersion, id},
		{"wrong version and junk id", `{"v":2,"id":"0","cmd":"Ping"}`, CodeBadVersion, ""},
		{"uppercase id", `{"v":1,"id":"` + strings.ToUpper(id) + `","cmd":"Ping"}`, CodeBadID, ""},
		{"not a uuid", `{"v":1,"id":"1","cmd":"Ping"}`, CodeBadID, ""},
		{"bad command name", `{"v":1,"id":"` + id + `","cmd":"ping; reboot"}`, CodeUnknownCmd, id},
		{"empty", ``, CodeBadVersion, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := ParseRequest([]byte(tc.line))
			if tc.code == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
			} else if err == nil || err.Code != tc.code {
				t.Fatalf("got %v, want code %s", err, tc.code)
			}
			if req.ID != tc.wantID {
				t.Fatalf("id %q, want %q", req.ID, tc.wantID)
			}
		})
	}
}

func TestDecodeStrictArgs(t *testing.T) {
	var a PingArgs
	if err := DecodeStrict(nil, &a); err != nil {
		t.Fatalf("no args: %v", err)
	}
	if err := DecodeStrict([]byte(`{}`), &a); err != nil {
		t.Fatalf("empty args: %v", err)
	}
	err := DecodeStrict([]byte(`{"cmd":"/bin/sh"}`), &a)
	if !errors.Is(err, &Error{Code: CodeUnknownField}) {
		t.Fatalf("unknown field: %v", err)
	}
	var r PingResult
	err = DecodeStrict([]byte(`{"helper":"netd","version":"x","protocol":"1"}`), &r)
	if !errors.Is(err, &Error{Code: CodeBadArgs}) {
		t.Fatalf("wrong type: %v", err)
	}
}

func TestEncodeLineLimit(t *testing.T) {
	b, err := EncodeLine(Response{V: 1, ID: id, OK: true, Result: []byte(`{}`)})
	if err != nil || !bytes.HasSuffix(b, []byte("}\n")) || bytes.Count(b, []byte("\n")) != 1 {
		t.Fatalf("%q %v", b, err)
	}
	big := Error{Code: CodeInternal, Message: strings.Repeat("x", MaxLine)}
	if _, err := EncodeLine(big); !errors.Is(err, &Error{Code: CodeLineTooLong}) {
		t.Fatalf("oversize: %v", err)
	}
}

func TestLookupIsTheWhitelist(t *testing.T) {
	if _, ok := Lookup(Netd, "Ping"); !ok {
		t.Fatal("netd Ping")
	}
	if _, ok := Lookup(Fixd, "Ping"); !ok {
		t.Fatal("fixd Ping")
	}
	for _, c := range []string{"ping", "Exec", "Shell", ""} {
		if _, ok := Lookup(Netd, c); ok {
			t.Fatalf("%q listed", c)
		}
	}
	seen := map[string]bool{}
	for _, c := range Commands {
		if seen[c.Name] || !ValidCmd(c.Name) || len(c.Helpers) == 0 {
			t.Fatalf("bad entry %+v", c)
		}
		seen[c.Name] = true
	}
}

// TestSchemasUpToDate fails when the committed schema files differ from
// what the Go types generate: run `go generate ./internal/helper/proto/...`.
func TestSchemasUpToDate(t *testing.T) {
	want, err := GenerateSchemas()
	if err != nil {
		t.Fatal(err)
	}
	got, err := CommittedSchemas()
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range want {
		if !bytes.Equal(got[name], b) {
			t.Errorf("schema/%s is out of date: run go generate ./internal/helper/proto/...", name)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("schema/%s belongs to no command: run go generate ./internal/helper/proto/...", name)
		}
	}
	if _, err := Schemas(); err != nil {
		t.Fatalf("committed schemas do not load: %v", err)
	}
}

func TestSchemasCheckTheEnvelope(t *testing.T) {
	s, err := Schemas()
	if err != nil {
		t.Fatal(err)
	}
	env := s[EnvelopeSchema]
	good := `{"v":1,"id":"` + id + `","ok":true,"result":{}}`
	if err := env.ValidateDef("response", []byte(good)); err != nil {
		t.Fatalf("good reply: %v", err)
	}
	for _, bad := range []string{
		`{"v":2,"id":"` + id + `","ok":true}`,
		`{"v":1,"id":"x","ok":true}`,
		`{"v":1,"id":"` + id + `"}`,
		`{"v":1,"id":"` + id + `","ok":true,"extra":1}`,
		`{"v":1,"id":"` + id + `","ok":false,"error":{"code":"Bad Code","message":""}}`,
		`{"v":1,"id":"` + id + `","ok":true,"result":[]}`,
	} {
		if err := env.ValidateDef("response", []byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	ping := s["Ping.json"]
	if err := ping.ValidateDef("result", []byte(`{"helper":"fixd","version":"1.9.0","protocol":1}`)); err != nil {
		t.Fatalf("good Ping: %v", err)
	}
	for _, bad := range []string{
		`{"helper":"broker","version":"1","protocol":1}`,
		`{"helper":"netd","version":"1"}`,
		`{"helper":"netd","version":"1","protocol":0}`,
		`{"helper":"netd","version":"1","protocol":1,"shell":true}`,
	} {
		if err := ping.ValidateDef("result", []byte(bad)); err == nil {
			t.Errorf("accepted Ping result %s", bad)
		}
	}
}

func FuzzParseRequest(f *testing.F) {
	f.Add([]byte(`{"v":1,"id":"` + id + `","cmd":"Ping","args":{}}`))
	f.Add([]byte(`{"v":1,"id":"` + id + `","cmd":"Ping","x":{}}`))
	f.Add([]byte(`[]`))
	f.Fuzz(func(t *testing.T, line []byte) {
		req, err := ParseRequest(line)
		if err == nil {
			if req.V != Version || !ValidID(req.ID) || !ValidCmd(req.Cmd) {
				t.Fatalf("accepted %q as %+v", line, req)
			}
			return
		}
		if req.ID != "" && !ValidID(req.ID) {
			t.Fatalf("refusal names id %q", req.ID)
		}
		if _, e := EncodeLine(Response{V: Version, ID: req.ID, Error: err}); e != nil {
			t.Fatalf("refusal does not encode: %v", e)
		}
	})
}
