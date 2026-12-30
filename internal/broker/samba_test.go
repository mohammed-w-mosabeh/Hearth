package broker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/sambaroot"
)

func TestSamba(t *testing.T) {
	ctx := context.Background()
	installed, joined := true, ""
	var asked []sambaroot.Request
	var fail error
	c := SambaConfig{
		Installed: func() bool { return installed },
		Ask: func(_ context.Context, q sambaroot.Request) (sambaroot.Reply, error) {
			asked = append(asked, q)
			if q.Op == sambaroot.OpStatus {
				return sambaroot.Reply{Status: &sambaroot.Status{Accounts: []string{"sam"}}}, fail
			}
			return sambaroot.Reply{}, fail
		},
		Name: func(uid uint32) (string, error) {
			if uid != 1000 {
				return "", Errorf(CodeRefused, "no")
			}
			return "sam", nil
		},
		Member: func(name string) (bool, bool) { return name != "" && name == joined, true },
		Active: func(pid int32) bool { return pid == 7 },
		Join:   func(_ context.Context, name string) error { joined = name; return nil },
	}
	ms := map[string]Method{}
	for _, m := range SambaMethods(c) {
		ms[m.Name] = m
	}
	sam := Caller{UID: 1000, PID: 7}
	v, err := ms["samba.status"].Handle(ctx, sam, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st := v.(SambaStatus); st.User != "sam" || st.Member || !st.Active {
		t.Errorf("%+v", st)
	}
	if ms["samba.status"].Privileged {
		t.Error("looking asks")
	}
	join, pass := ms["samba.enable_user"], ms["samba.set_password"]
	if !join.Privileged || !pass.Privileged || join.Action != ActionSambaJoin || pass.Action != ActionSambaPassword {
		t.Error("not guarded")
	}
	if err := join.Check(ctx, json.RawMessage(`{"user":"root"}`)); code(err) != CodeBadParams {
		t.Error(err)
	}
	if _, err := join.Handle(ctx, sam, nil); err != nil || joined != "sam" {
		t.Error(err, joined)
	}
	joined = ""
	if _, err := join.Handle(ctx, Caller{UID: 0}, nil); code(err) != CodeRefused || joined != "" {
		t.Error(err)
	}
	for _, bad := range []string{``, `{}`, `{"password":"short"}`, `{"password":"two\nlines yes"}`, `{"password":"nul\u0000 inside"}`, `{"password":"long enough","user":"eve"}`, `{"password":7}`, `{"password":"` + strings.Repeat("a", 128) + `"}`} {
		if err := pass.Check(ctx, json.RawMessage(bad)); code(err) != CodeBadParams {
			t.Errorf("%s: %v", bad, err)
		}
	}
	p := json.RawMessage(`{"password":"correct horse"}`)
	if err := pass.Check(ctx, p); err != nil {
		t.Error(err)
	}
	if got := string(pass.Redact(p)); strings.Contains(got, "horse") {
		t.Error(got)
	}
	asked = nil
	if _, err := pass.Handle(ctx, sam, p); err != nil || len(asked) != 1 || asked[0] != (sambaroot.Request{Op: "password", User: "sam", Password: "correct horse"}) {
		t.Error(err, asked)
	}
	fail = errors.New("smbpasswd: correct horse")
	if _, err := pass.Handle(ctx, sam, p); code(err) != CodeFailed || strings.Contains(err.Error(), "horse") {
		t.Error(err)
	}
	installed = false
	for name, q := range map[string]json.RawMessage{"samba.enable_user": nil, "samba.set_password": p} {
		if err := ms[name].Check(ctx, q); code(err) != CodeNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, uid := range []uint32{0, 33, 999, 65534, 4000000000} {
		if n, err := accountName(uid); err == nil {
			t.Errorf("%d is %s", uid, n)
		}
	}
}
