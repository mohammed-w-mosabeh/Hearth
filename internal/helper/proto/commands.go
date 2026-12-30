package proto

import "slices"

// Command is one entry of the closed command list: its name, which helpers
// serve it, and the Go types of its args and result. A helper can only
// dispatch a command listed here for it (server.New checks), and every
// command here has a generated schema.
type Command struct {
	Name    string
	Helpers []string
	// Doc is the schema's description.
	Doc string
	// Args and Result are zero values of the types; the schema generator
	// reflects on them.
	Args   any
	Result any
	// Stream: after the result, the connection carries the helper's
	// events (Events) until either side closes it.
	Stream bool
}

// Commands is the closed list, in the order of the spec's section 8.1.
// Later phases add entries here first.
var Commands = []Command{
	{
		Name:    "Ping",
		Helpers: []string{Netd, Fixd},
		Doc:     "Health check: the helper's version and protocol version.",
		Args:    PingArgs{},
		Result:  PingResult{},
	},
	{
		Name:    "GetStatus",
		Helpers: []string{Netd},
		Doc:     "Current network, metered state, netd's state and whether the hissa table is present.",
		Args:    GetStatusArgs{},
		Result:  GetStatusResult{},
	},
	{
		Name:    "ListApps",
		Helpers: []string{Netd},
		Doc:     "Known app keys with live counters for the current metered session.",
		Args:    ListAppsArgs{},
		Result:  ListAppsResult{},
	},
	{
		Name:    "Subscribe",
		Helpers: []string{Netd},
		Doc:     "Acknowledge, then stream the helper's events on this connection until it closes.",
		Args:    SubscribeArgs{},
		Result:  SubscribeResult{},
		Stream:  true,
	},
	{
		Name:    "SetNetworkPolicy",
		Helpers: []string{Netd},
		Doc:     "Set a network's metered policy (auto, always, never, watch) and NetworkManager's connection.metered to match.",
		Args:    SetNetworkPolicyArgs{},
		Result:  SetNetworkPolicyResult{},
	},
	{
		Name:    "SetProfile",
		Helpers: []string{Netd},
		Doc:     "Give a network its profile (default action, fail mode, rules with speed limits and caps per app) and data plan, and apply them if the network is current and Hissa is active on it.",
		Args:    SetProfileArgs{},
		Result:  SetProfileResult{},
	},
	{
		Name:    "SetRule",
		Helpers: []string{Netd},
		Doc:     "Change one app's action in the profile a network already has, or for the current session only.",
		Args:    SetRuleArgs{},
		Result:  SetRuleResult{},
	},
	{
		Name:    "PauseHissa",
		Helpers: []string{Netd},
		Doc:     "Remove the hissa table and stop counting until ResumeHissa.",
		Args:    PauseHissaArgs{},
		Result:  PauseResult{},
	},
	{
		Name:    "ResumeHissa",
		Helpers: []string{Netd},
		Doc:     "Count and enforce again after PauseHissa.",
		Args:    ResumeHissaArgs{},
		Result:  PauseResult{},
	},
	{
		Name:    "GetMachine",
		Helpers: []string{Fixd},
		Doc:     "The machine fingerprint: model, firmware, CPU, GPUs, kernel and release, with a salted hash and no serial number.",
		Args:    GetMachineArgs{},
		Result:  GetMachineResult{},
	},
	{
		Name:    "RunProbe",
		Helpers: []string{Fixd},
		Doc:     "Run one hardware probe by key and return its status and evidence. Automatic probes only read; the guided ones also put the machine to sleep for half a minute, take one camera picture, or watch for a key or touch.",
		Args:    RunProbeArgs{},
		Result:  RunProbeResult{},
	},
	{
		Name:    "ListRecipes",
		Helpers: []string{Fixd},
		Doc:     "The fix recipes that match this machine, the administrator's own included.",
		Args:    ListRecipesArgs{},
		Result:  ListRecipesResult{},
	},
	{
		Name:    "DryRunRecipe",
		Helpers: []string{Fixd},
		Doc:     "Every change a recipe would make here, with the plan's hash. Changes nothing.",
		Args:    DryRunRecipeArgs{},
		Result:  DryRunRecipeResult{},
	},
	{
		Name:    "ApplyRecipe",
		Helpers: []string{Fixd},
		Doc:     "Write a restore point, then make the changes DryRunRecipe showed; undo them all if one fails.",
		Args:    ApplyRecipeArgs{},
		Result:  FixResult{},
	},
	{
		Name:    "Revert",
		Helpers: []string{Fixd},
		Doc:     "Put back everything one fix changed.",
		Args:    RevertArgs{},
		Result:  FixResult{},
	},
	{
		Name:    "ListFixes",
		Helpers: []string{Fixd},
		Doc:     "Fixes with their restore points, the newest first.",
		Args:    ListFixesArgs{},
		Result:  ListFixesResult{},
	},
	{
		Name:    "VerifyFix",
		Helpers: []string{Fixd},
		Doc:     "Run a fix's probe and record whether the problem is gone.",
		Args:    VerifyFixArgs{},
		Result:  FixResult{},
	},
	{
		Name:    "StartKernelOnce",
		Helpers: []string{Fixd},
		Doc:     "Start an installed kernel at the next boot only. Asks for the administrator's password.",
		Args:    StartKernelOnceArgs{},
		Result:  StartKernelOnceResult{},
	},
}

// Lookup returns the command named name that helper serves.
func Lookup(helper, name string) (Command, bool) {
	for _, c := range Commands {
		if c.Name == name && slices.Contains(c.Helpers, helper) {
			return c, true
		}
	}
	return Command{}, false
}

// PingArgs is Ping's args: none.
type PingArgs struct{}

// PingResult is Ping's result.
type PingResult struct {
	// Helper is "netd" or "fixd".
	Helper string `json:"helper" schema:"enum=netd|fixd"`
	// Version is the helper's build version.
	Version string `json:"version" schema:"maxLength=128"`
	// Protocol is the protocol version the helper speaks.
	Protocol int `json:"protocol" schema:"minimum=1"`
}
