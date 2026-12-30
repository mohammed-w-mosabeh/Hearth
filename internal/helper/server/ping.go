package server

import (
	"context"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// PingRoute is the Ping command every helper serves.
func PingRoute(helper, version string) Route {
	return Typed("Ping", func(context.Context, Peer, proto.PingArgs) (proto.PingResult, error) {
		return proto.PingResult{Helper: helper, Version: proto.Truncate(version, 128), Protocol: proto.Version}, nil
	})
}
