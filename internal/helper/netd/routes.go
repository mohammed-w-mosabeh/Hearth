package netd

import (
	"context"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/server"
)

// Routes is hearth-netd's dispatch table beyond Ping.
func (d *Daemon) Routes() []server.Route {
	subscribe := server.Typed("Subscribe", func(context.Context, server.Peer, proto.SubscribeArgs) (proto.SubscribeResult, error) {
		return proto.SubscribeResult{Events: proto.EventNames(proto.Netd)}, nil
	})
	subscribe.Stream = func(ctx context.Context, _ server.Peer, emit server.Emit) {
		d.Stream(ctx, emit)
	}
	return []server.Route{
		server.Typed("GetStatus", func(context.Context, server.Peer, proto.GetStatusArgs) (proto.GetStatusResult, error) {
			return d.Status(), nil
		}),
		server.Typed("ListApps", func(context.Context, server.Peer, proto.ListAppsArgs) (proto.ListAppsResult, error) {
			return d.Apps(), nil
		}),
		subscribe,
		server.Typed("SetNetworkPolicy", func(ctx context.Context, _ server.Peer, a proto.SetNetworkPolicyArgs) (proto.SetNetworkPolicyResult, error) {
			return d.SetPolicy(ctx, a.NMUUID, a.Policy)
		}),
		server.Typed("SetProfile", func(ctx context.Context, _ server.Peer, a proto.SetProfileArgs) (proto.SetProfileResult, error) {
			applied, err := d.SetProfile(ctx, a.NMUUID, a.Profile, a.Plan)
			return proto.SetProfileResult{NMUUID: a.NMUUID, Applied: applied}, err
		}),
		server.Typed("SetRule", func(ctx context.Context, _ server.Peer, a proto.SetRuleArgs) (proto.SetRuleResult, error) {
			switch a.Action {
			case proto.ActionAllow, proto.ActionBlock, proto.ActionDefault:
			default:
				return proto.SetRuleResult{}, proto.Errorf(proto.CodeBadArgs, "action must be allow, block or default")
			}
			set := d.SetRule
			if a.Once {
				set = d.SetOnce
			}
			applied, err := set(ctx, a.NMUUID, a.Key, a.Action)
			return proto.SetRuleResult{NMUUID: a.NMUUID, Applied: applied}, err
		}),
		server.Typed("PauseHissa", func(ctx context.Context, _ server.Peer, _ proto.PauseHissaArgs) (proto.PauseResult, error) {
			return d.SetPaused(ctx, true)
		}),
		server.Typed("ResumeHissa", func(ctx context.Context, _ server.Peer, _ proto.ResumeHissaArgs) (proto.PauseResult, error) {
			return d.SetPaused(ctx, false)
		}),
	}
}
