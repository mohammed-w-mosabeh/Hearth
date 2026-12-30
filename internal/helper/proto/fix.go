package proto

// Tabib's fixes on hearth-fixd (spec 5.7, Phase 7). A recipe names typed
// steps and nothing else: no command line, no path of its own choice.

// Risk of a recipe.
const (
	RiskUser   = "user"   // the user's own session
	RiskSystem = "system" // files under /etc, packages
	RiskBoot   = "boot"   // kernel parameters: tried for one boot first
)

// When a fix takes effect.
const (
	TakesNow    = "now"
	TakesLogin  = "login"
	TakesReboot = "reboot"
)

// States of a fix.
const (
	FixApplying  = "applying"  // not finished; undone when the helper starts again
	FixTrial     = "trial"     // boot level: waits for, or is in, its trial boot
	FixApplied   = "applied"   // in place, not verified
	FixVerified  = "verified"  // in place, and its probe no longer finds the problem
	FixReverted  = "reverted"  // undone
	FixReverting = "reverting" // being undone
	FixFailed    = "failed"    // did not apply, and was undone; or could not be undone: see Error
)

// ListRecipesArgs is ListRecipes's args: none.
type ListRecipesArgs struct{}

// Symptom is what a probe finds where the recipe helps.
type Symptom struct {
	Probe   string `json:"probe" schema:"maxLength=64"`
	Finding string `json:"finding" schema:"maxLength=64"`
	// Package narrows a finding that names a Debian package.
	Package string `json:"package" schema:"maxLength=100"`
}

// Recipe is one recipe that matches this machine.
type Recipe struct {
	ID      string  `json:"id" schema:"pattern=^[a-z0-9][a-z0-9-]{2,63}$"`
	Version int     `json:"version" schema:"minimum=1"`
	Title   string  `json:"title" schema:"maxLength=200"`
	Risk    string  `json:"risk" schema:"enum=user|system|boot"`
	Takes   string  `json:"takes" schema:"enum=now|login|reboot"`
	Symptom Symptom `json:"symptom"`
	Verify  string  `json:"verify" schema:"maxLength=64"`
	// Steps are the step types, in order.
	Steps   []string `json:"steps"`
	Sources []string `json:"sources"`
	// Local: from /etc/hearth/tabib/recipes, not shipped with Hearth.
	Local  bool   `json:"local"`
	SHA256 string `json:"sha256" schema:"pattern=^[0-9a-f]{64}$"`
	// Fix is the id of the fix that has it in place, or 0.
	Fix int64 `json:"fix" schema:"minimum=0"`
}

// ListRecipesResult is ListRecipes's result.
type ListRecipesResult struct {
	Recipes []Recipe `json:"recipes"`
	// Bad names local recipe files that were refused, with the reason.
	Bad []string `json:"bad"`
}

// DryRunRecipeArgs names the recipe.
type DryRunRecipeArgs struct {
	ID string `json:"id" schema:"pattern=^[a-z0-9][a-z0-9-]{2,63}$"`
}

// Change is one thing a recipe would do.
type Change struct {
	// Kind kept: done only after the trial boot passed its check.
	Kind string `json:"kind" schema:"enum=file|section|setting|package|command|kept"`
	// Target is a path, a package or a command line.
	Target string `json:"target" schema:"maxLength=600"`
	// Content is the new file or section, or the new value.
	Content string `json:"content" schema:"maxLength=6000"`
	// Before is the old value of a setting.
	Before string `json:"before" schema:"maxLength=300"`
}

// DryRunRecipeResult is the preview. Plan is its hash: ApplyRecipe takes
// it back, so what is applied is what was shown.
type DryRunRecipeResult struct {
	Recipe  Recipe   `json:"recipe"`
	Changes []Change `json:"changes"`
	Plan    string   `json:"plan" schema:"pattern=^[0-9a-f]{64}$"`
	// Blocked is why it cannot be applied now, or empty.
	Blocked string `json:"blocked" schema:"pattern=^[a-z_]{0,64}$"`
	// Detail is about Blocked: a package, a path.
	Detail string `json:"detail" schema:"maxLength=300"`
}

// ApplyRecipeArgs applies what DryRunRecipe showed.
type ApplyRecipeArgs struct {
	ID   string `json:"id" schema:"pattern=^[a-z0-9][a-z0-9-]{2,63}$"`
	Plan string `json:"plan" schema:"pattern=^[0-9a-f]{64}$"`
}

// Fix is one applied, or once applied, recipe with its restore point.
type Fix struct {
	ID         int64  `json:"id" schema:"minimum=1"`
	Recipe     string `json:"recipe" schema:"maxLength=64"`
	Version    int    `json:"version" schema:"minimum=1"`
	Title      string `json:"title" schema:"maxLength=200"`
	Risk       string `json:"risk" schema:"enum=user|system|boot"`
	Takes      string `json:"takes" schema:"enum=now|login|reboot"`
	Verify     string `json:"verify" schema:"maxLength=64"`
	State      string `json:"state" schema:"enum=applying|trial|applied|verified|reverted|reverting|failed"`
	CreatedAt  string `json:"created_at" schema:"maxLength=40"`
	RevertedAt string `json:"reverted_at" schema:"maxLength=40"`
	// Paths and Packages are what the restore point covers.
	Paths    []string `json:"paths"`
	Packages []string `json:"packages"`
	// Rebooted: the machine has started again since the fix was applied.
	Rebooted bool `json:"rebooted"`
	// UserAudio: the user's audio session must restart to pick it up.
	UserAudio bool   `json:"user_audio"`
	Error     string `json:"error" schema:"maxLength=300"`
}

// FixResult is the result of ApplyRecipe, Revert and VerifyFix.
type FixResult struct {
	Fix Fix `json:"fix"`
	// Found lists what the verify probe still finds, as finding codes.
	Found []string `json:"found"`
}

// RevertArgs names the fix.
type RevertArgs struct {
	ID int64 `json:"id" schema:"minimum=1"`
}

// VerifyFixArgs names the fix. Passed is the outcome of a probe that only
// hearthd knows (Asked), and is refused for any other.
type VerifyFixArgs struct {
	ID     int64 `json:"id" schema:"minimum=1"`
	Passed *bool `json:"passed,omitempty"`
}

// ListFixesArgs is ListFixes's args: none.
type ListFixesArgs struct{}

// ListFixesResult has the newest fix first.
type ListFixesResult struct {
	Fixes []Fix `json:"fixes"`
}

// StartKernelOnceArgs names an installed kernel.
type StartKernelOnceArgs struct {
	Kernel string `json:"kernel" schema:"pattern=^[0-9][A-Za-z0-9._+~-]{0,99}$"`
}

// StartKernelOnceResult is StartKernelOnce's result.
type StartKernelOnceResult struct {
	Kernel string `json:"kernel" schema:"maxLength=100"`
}
