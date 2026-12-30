package broker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/system"
)

// oneshot plays systemd: each unit runs do when started and then has ended.
type oneshot struct {
	mu      sync.Mutex
	do      map[string]func() bool // false: it goes on until it is stopped
	ended   uint64
	stopped []string
}

func (o *oneshot) Close() error { return nil }

func (o *oneshot) Call(_ context.Context, _ string, _ dbus.ObjectPath, method string, out []any, args ...any) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch method[strings.LastIndexByte(method, '.')+1:] {
	case "LoadUnit":
		*out[0].(*dbus.ObjectPath) = "/unit"
	case "StartUnit":
		o.ended = 0
		if o.do[args[0].(string)]() {
			o.ended = uint64(time.Now().UnixMicro()) + 1
		}
	case "StopUnit":
		o.stopped = append(o.stopped, args[0].(string))
	}
	return nil
}

func (o *oneshot) GetAll(context.Context, string, dbus.ObjectPath, string) (map[string]dbus.Variant, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	state := "inactive"
	if o.ended == 0 {
		state = "activating"
	}
	return map[string]dbus.Variant{"ActiveState": dbus.MakeVariant(state), "StateChangeTimestamp": dbus.MakeVariant(max(o.ended, 1))}, nil
}

func diskSpace(t *testing.T, do map[string]func() bool) (methods map[string]Method, dir string, sd *oneshot) {
	t.Helper()
	dir = t.TempDir()
	passwd := filepath.Join(dir, "passwd")
	_ = os.WriteFile(passwd, []byte("me:x:1000:1000::/home/me:/bin/sh\nyou:x:1001:1001::/data/you:/bin/sh\n"), 0o600)
	sd = &oneshot{do: do}
	methods = map[string]Method{}
	for _, m := range DiskSpaceMethods(DiskSpaceConfig{Dir: dir, Passwd: passwd, Poll: time.Millisecond,
		Bus:    func(context.Context) (SystemBus, error) { return sd, nil },
		Mounts: func() ([]string, error) { return []string{"/", "/data"}, nil }}) {
		if !m.Privileged || m.Action != ActionSpaceRead || m.Check == nil {
			t.Errorf("%s is not guarded", m.Name)
		}
		methods[m.Name] = m
	}
	return methods, dir, sd
}

func TestScanMountRefusesBadParams(t *testing.T) {
	ms, _, _ := diskSpace(t, nil)
	for _, p := range []string{``, `null`, `{}`, `{"mount":"/home","depth":3}`, `{"mount":"/data/","depth":3}`, `{"mount":"/data/..","depth":3}`, `{"mount":"data","depth":3}`,
		`{"mount":"/data","depth":0}`, `{"mount":"/data","depth":7}`, `{"mount":"/data","depth":1.5}`, `{"mount":"/data","depth":3,"root":"/"}`, `{"mount":["/"],"depth":3}`} {
		if err := ms["space.scan_mount"].Check(context.Background(), json.RawMessage(p)); err == nil {
			t.Errorf("%s was accepted", p)
		}
	}
	if err := ms["space.scan_mount"].Check(context.Background(), json.RawMessage(`{"mount":"/data","depth":6}`)); err != nil {
		t.Error(err)
	}
	if err := ms["space.deleted_open_files"].Check(context.Background(), json.RawMessage(`{"pid":1}`)); err == nil {
		t.Error("params were accepted")
	}
}

func TestScanMountStreams(t *testing.T) {
	var dir string
	ms, d, sd := diskSpace(t, map[string]func() bool{SpaceScanUnit: func() bool {
		b, err := os.ReadFile(filepath.Join(dir, system.RequestFile)) // #nosec G304 -- a test's own folder
		if err != nil || string(b) != `{"mount":"/data","depth":4,"uid":1000}` {
			t.Errorf("request %s, %v", b, err)
		}
		_ = system.Write(filepath.Join(dir, system.SnapshotFile), []byte("snap"))
		return true
	}})
	dir = d
	var last ScanMountItem
	err := ms["space.scan_mount"].Stream(context.Background(), Caller{UID: 1000}, json.RawMessage(`{"mount":"/data","depth":4}`), func(v any) error { last = v.(ScanMountItem); return nil })
	if err != nil || string(last.Snapshot) != "snap" {
		t.Errorf("%q, %v", last.Snapshot, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "space-*")); len(left) > 0 {
		t.Errorf("left %v", left)
	}
	// One that is given up is stopped.
	ctx, cancel := context.WithCancel(context.Background())
	sd.do[SpaceScanUnit] = func() bool {
		_ = system.Write(filepath.Join(dir, system.ProgressFile), []byte(`{"files":7,"dirs":1,"bytes":2,"errors":0}`))
		return false
	}
	err = ms["space.scan_mount"].Stream(ctx, Caller{UID: 1000}, json.RawMessage(`{"mount":"/","depth":1}`), func(v any) error {
		if p := v.(ScanMountItem).Progress; p == nil || p.Files != 7 {
			t.Errorf("progress %+v", p)
		}
		cancel()
		return nil
	})
	if err == nil || len(sd.stopped) != 1 || sd.stopped[0] != SpaceScanUnit {
		t.Errorf("%v, stopped %v", err, sd.stopped)
	}
}

func TestGhostsHideOtherHomes(t *testing.T) {
	var dir string
	ms, d, sd := diskSpace(t, map[string]func() bool{SpaceGhostUnit: func() bool {
		_ = system.Write(filepath.Join(dir, system.GhostFile), []byte(`{"files":[{"pid":1,"path":"/home/me/a"},{"pid":2,"path":"/data/you/secret"},{"pid":3,"path":"/var/log/x"}],"by_dev":{"5":9}}`))
		return true
	}})
	dir = d
	got, err := ms["space.deleted_open_files"].Handle(context.Background(), Caller{UID: 1000}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	for _, want := range []string{`"/home/me/a"`, `"/data/you/…"`, `"/var/log/x"`, `"5":9`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	sd.do[SpaceGhostUnit] = func() bool { return true } // it wrote nothing
	if _, err := ms["space.deleted_open_files"].Handle(context.Background(), Caller{UID: 1000}, nil); err == nil {
		t.Error("an old result was used")
	}
}

func FuzzScanMountParams(f *testing.F) {
	f.Add(`{"mount":"/data","depth":6}`)
	f.Add(`{"mount":"/data/../etc","depth":-1}`)
	ms := DiskSpaceMethods(DiskSpaceConfig{Mounts: func() ([]string, error) { return []string{"/", "/data"}, nil }})
	f.Fuzz(func(t *testing.T, p string) {
		if ms[0].Check(context.Background(), json.RawMessage(p)) == nil {
			var v ScanMountParams
			if json.Unmarshal([]byte(p), &v) != nil || v.Mount != "/" && v.Mount != "/data" || v.Depth < 1 || v.Depth > system.MaxDepth {
				t.Fatalf("accepted %s", p)
			}
		}
		_ = ms[1].Check(context.Background(), json.RawMessage(p))
	})
}
