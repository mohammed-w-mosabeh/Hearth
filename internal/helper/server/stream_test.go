package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/client"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

func subscribeRoute(st Streamer) Route {
	r := Typed("Subscribe", func(context.Context, Peer, proto.SubscribeArgs) (proto.SubscribeResult, error) {
		return proto.SubscribeResult{Events: proto.EventNames(proto.Netd)}, nil
	})
	r.Stream = st
	return r
}

func TestSubscribeStreamsCheckedEvents(t *testing.T) {
	ended := make(chan struct{})
	h := start(t, Config{Routes: []Route{subscribeRoute(func(ctx context.Context, _ Peer, emit Emit) {
		defer close(ended)
		emit("UnitSeen", proto.UnitSeen{Key: "desktop:firefox", Kind: "desktop", Name: "firefox"})
		// Not in proto.Events: refused on the helper's side, never sent.
		if emit("Reboot", map[string]any{}) {
			t.Error("emit sent an event outside proto.Events")
		}
		emit("UnitSeen", proto.UnitSeen{Key: "unit:apt-daily.service", Kind: "unit", Name: "apt-daily"})
		<-ctx.Done()
	})}})

	ctx, cancel := context.WithCancel(context.Background())
	var got []string
	errc := make(chan error, 1)
	go func() {
		errc <- h.client().Subscribe(ctx, func(name string, data json.RawMessage) {
			var u proto.UnitSeen
			if err := proto.DecodeStrict(data, &u); err != nil {
				t.Error(err)
			}
			got = append(got, name+" "+u.Key)
			if len(got) == 2 {
				cancel()
			}
		})
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Subscribe ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no events")
	}
	if len(got) != 2 || got[0] != "UnitSeen desktop:firefox" || got[1] != "UnitSeen unit:apt-daily.service" {
		t.Fatalf("events %q", got)
	}
	// The client hung up: the stream's context ends.
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end when the client hung up")
	}
	if e := h.audit.last(t); e.Cmd != "Subscribe" || !e.OK {
		t.Fatalf("audit %+v", e)
	}
}

func TestStreamerOnlyWithStreamCommands(t *testing.T) {
	ping := PingRoute(proto.Netd, "x")
	ping.Stream = func(context.Context, Peer, Emit) {}
	if _, err := New(Config{Helper: proto.Netd, Routes: []Route{ping}, Audit: &memAudit{}}); err == nil {
		t.Error("Ping accepted a Streamer")
	}
	if _, err := New(Config{Helper: proto.Netd, Routes: []Route{subscribeRoute(nil)}, Audit: &memAudit{}}); err == nil {
		t.Error("Subscribe accepted without a Streamer")
	}
}

func TestCheckEventRefusesBadData(t *testing.T) {
	for _, line := range []string{
		`{"v":1,"event":"UnitSeen","data":{"key":"desktop:firefox","kind":"desktop","name":"f","extra":1}}`,
		`{"v":1,"event":"UnitSeen","data":{"key":"rm -rf","kind":"desktop","name":"f"}}`,
		`{"v":1,"event":"Ping","data":{}}`,
		`{"v":2,"event":"UnitSeen","data":{"key":"desktop:firefox","kind":"desktop","name":"f"}}`,
	} {
		if _, _, err := checkEvent(proto.Netd, line); err == nil {
			t.Errorf("accepted %s", line)
		}
	}
	if _, _, err := checkEvent(proto.Fixd, `{"v":1,"event":"UnitSeen","data":{"key":"desktop:firefox","kind":"desktop","name":"f"}}`); err == nil {
		t.Error("fixd may not send netd's events")
	}
}

func checkEvent(helper, line string) (string, json.RawMessage, error) {
	return client.CheckEvent(helper, []byte(line))
}
