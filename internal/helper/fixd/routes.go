package fixd

import (
	"context"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd/fix"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/server"
	"github.com/mohammed-w-mosabeh/hearth/internal/polkit"
)

// Routes are hearth-fixd's Tabib commands over env. stateDir holds the
// machine hash's salt.
//
// allow asks the caller for the administrator's password before a change to
// how the machine starts: Hearth itself could be the one compromised.
func Routes(env *Env, stateDir string, fixes *fix.Engine, allow func(ctx context.Context, p server.Peer) bool) []server.Route {
	fixes.Probe = func(ctx context.Context, key string) (proto.RunProbeResult, error) { return RunProbe(ctx, env, key) }
	apply := server.Typed("ApplyRecipe", func(ctx context.Context, p server.Peer, a proto.ApplyRecipeArgs) (proto.FixResult, error) {
		if fixes.Risk(a.ID) == proto.RiskBoot && allow(ctx, p) {
			ctx = fix.WithConsent(ctx)
		}
		env.snapshot(ctx)
		return fixes.Apply(ctx, a.ID, a.Plan)
	})
	revert := server.Typed("Revert", func(ctx context.Context, _ server.Peer, a proto.RevertArgs) (proto.FixResult, error) {
		env.snapshot(ctx)
		return fixes.Revert(ctx, a.ID)
	})
	once := server.Typed("StartKernelOnce", func(ctx context.Context, p server.Peer, a proto.StartKernelOnceArgs) (proto.StartKernelOnceResult, error) {
		if allow(ctx, p) {
			ctx = fix.WithConsent(ctx)
		}
		return fixes.StartOnce(ctx, a.Kernel)
	})
	apply.Timeout, revert.Timeout = fix.Timeout, fix.Timeout // packages take minutes
	once.Timeout = 5 * time.Minute                           // a password takes its time
	return []server.Route{
		apply, revert, once,
		server.Typed("ListRecipes", func(ctx context.Context, _ server.Peer, _ proto.ListRecipesArgs) (proto.ListRecipesResult, error) {
			return fixes.Recipes(ctx)
		}),
		server.Typed("DryRunRecipe", func(ctx context.Context, _ server.Peer, a proto.DryRunRecipeArgs) (proto.DryRunRecipeResult, error) {
			return fixes.DryRun(ctx, a.ID)
		}),
		server.Typed("ListFixes", func(ctx context.Context, _ server.Peer, _ proto.ListFixesArgs) (proto.ListFixesResult, error) {
			return fixes.Fixes(ctx)
		}),
		server.Typed("VerifyFix", func(ctx context.Context, _ server.Peer, a proto.VerifyFixArgs) (proto.FixResult, error) {
			return fixes.Verify(ctx, a.ID, a.Passed)
		}),
		server.Typed("GetMachine", func(context.Context, server.Peer, proto.GetMachineArgs) (proto.GetMachineResult, error) {
			salt, err := Salt(stateDir)
			if err != nil {
				return proto.GetMachineResult{}, err // details go to the journal only
			}
			return Machine(env.Root, salt), nil
		}),
		server.Typed("RunProbe", func(ctx context.Context, _ server.Peer, a proto.RunProbeArgs) (proto.RunProbeResult, error) {
			return RunProbe(ctx, env, a.Probe)
		}),
	}
}

// PolkitBoot is the action asked for before the start of the machine changes.
const PolkitBoot = "org.hearth.tabib.boot"

// AskPolkit asks polkit whether the caller may change how the machine starts.
func AskPolkit(ctx context.Context, p server.Peer) bool {
	conn, err := dbusx.SystemBus(ctx)
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()
	ok, err := polkit.Check(ctx, conn, polkit.Process{PID: p.PID, UID: p.UID, Start: polkit.StartTime("/proc", p.PID)}, PolkitBoot, nil)
	return ok && err == nil
}
