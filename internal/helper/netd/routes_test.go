package netd

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/client"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/server"
)

// TestRoutesOverTheSocket runs the daemon behind the real server and calls
// it with the real client, so every reply and event is checked against the
// committed schemas.
func TestRoutesOverTheSocket(t *testing.T) {
	r := newRig(t, hotspot, "")
	defer r.stop()
	waitFor(t, "metering", func() bool { return r.d.Status().State == proto.StateMetering })

	srv, err := server.New(server.Config{
		Helper:  proto.Netd,
		Routes:  append([]server.Route{server.PingRoute(proto.Netd, "test")}, r.d.Routes()...),
		Allowed: func(server.Peer) bool { return true },
		Audit:   &audit.Writer{Path: filepath.Join(r.dir, "audit.log")},
		Log:     slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(r.dir, "netd.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx, ln) }()
	c := &client.Client{Helper: proto.Netd, Path: sock, Timeout: 5 * time.Second}

	var st proto.GetStatusResult
	if err := c.Call(ctx, "GetStatus", proto.GetStatusArgs{}, &st); err != nil {
		t.Fatal(err)
	}
	if st.State != proto.StateMetering || !st.Network.Metered || st.Network.Kind != "wifi" || !st.TablePresent {
		t.Fatalf("GetStatus %+v", st)
	}
	var apps proto.ListAppsResult
	if err := c.Call(ctx, "ListApps", proto.ListAppsArgs{}, &apps); err != nil {
		t.Fatal(err)
	}
	if apps.SessionStartedAt == "" {
		t.Fatalf("ListApps %+v", apps)
	}

	sctx, scancel := context.WithCancel(ctx)
	got := make(chan string, 16)
	done := make(chan error, 1)
	go func() {
		done <- c.Subscribe(sctx, func(name string, _ json.RawMessage) { got <- name })
	}()
	for _, want := range []string{"NetworkChanged", "DeferChanged", "CountersFlush"} {
		select {
		case name := <-got:
			if name != want {
				t.Fatalf("event %s, want %s", name, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s", want)
		}
	}
	scancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Subscribe ended with %v", err)
	}

	var pol proto.SetNetworkPolicyResult
	err = c.Call(ctx, "SetNetworkPolicy", proto.SetNetworkPolicyArgs{NMUUID: "../etc", Policy: "always"}, &pol)
	var pe *proto.Error
	if !errors.As(err, &pe) || pe.Code != proto.CodeBadArgs {
		t.Fatalf("bad uuid: %v", err)
	}
	if err := c.Call(ctx, "SetNetworkPolicy", proto.SetNetworkPolicyArgs{NMUUID: testUUID, Policy: proto.PolicyNever}, &pol); err != nil {
		t.Fatal(err)
	}
	if pol.Current.Metered || !pol.NMUpdated {
		t.Fatalf("SetNetworkPolicy %+v", pol)
	}
	b, err := os.ReadFile(filepath.Join(r.dir, "audit.log"))
	if err != nil || len(b) == 0 {
		t.Fatalf("no audit: %v", err)
	}
}
