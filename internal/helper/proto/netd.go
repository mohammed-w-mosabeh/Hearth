package proto

// Hissa's commands and events on hearth-netd (spec 8.1, Phase 2). Every
// type here is part of the protocol: the schema generator reflects on it
// and the committed schemas are checked for drift.

// AppKeyPattern is the shape of an app key (spec 5.6): a kind and a name,
// or "unknown" for traffic no scope owns.
const AppKeyPattern = `^(unknown|(desktop|flatpak|snap|unit|docker|cmd):[A-Za-z0-9][A-Za-z0-9._@+-]{0,119})$`

// Metered policies a network can have.
const (
	PolicyAuto   = "auto"
	PolicyAlways = "always"
	PolicyNever  = "never"
	// PolicyWatch counts and applies the profile although the network is not
	// metered: updates are not held and nobody is told to save data.
	PolicyWatch = "watch"
)

// netd states, as GetStatus and NetworkChanged report them.
const (
	// StateUnmetered: Hissa is not active here; no hissa table, nothing counted, no cost.
	StateUnmetered = "unmetered"
	// StateMetering: table present, counting.
	StateMetering = "metering"
	// StateDegraded: active but counting failed (Reason says why); the
	// table is removed (fail-open) unless the profile is fail-closed.
	StateDegraded = "degraded"
	// StatePaused: active, but the user paused Hissa: no table.
	StatePaused = "paused"
)

// What a profile does with an app.
const (
	ActionAllow = "allow"
	ActionBlock = "block"
	// ActionThrottle allows an app up to its rule's rate, each way.
	ActionThrottle = "throttle"
	// ActionDefault, in SetRule only, removes the app's rule.
	ActionDefault = "default"
	// ActionEssential, in counters only: always allowed (DHCP, the
	// resolver, NetworkManager, Hearth), whatever the profile says.
	ActionEssential = "essential"
)

// Fail modes: what happens to the table when netd dies.
const (
	// FailOpen: the kernel removes the table with netd's socket.
	FailOpen = "open"
	// FailClosed: the table stays and keeps blocking.
	FailClosed = "closed"
)

// Periods a cap can cover.
const (
	PeriodSession = "session"
	PeriodDay     = "day"
	PeriodCycle   = "cycle"
)

// Cap levels: near is NearPercent of the cap.
const (
	NearPercent  = 80
	LevelNear    = "near"
	LevelReached = "reached"
)

// Bounds of a rule's numbers. A megabyte is 1,000,000 bytes, as in a data
// plan; a rate is in kilobytes (1,000 bytes) per second. Below MinRateKB a
// connection would rarely get one full packet through.
const (
	MinRateKB = 8
	MaxRateKB = 1_000_000
	MaxCapMB  = 10_000_000
)

// MaxRules bounds a profile's rules, so SetProfile fits one line.
const MaxRules = 256

// Network is the current network as netd sees it. Connected false means
// no active connection: every other field is then empty.
type Network struct {
	Connected bool   `json:"connected"`
	NMUUID    string `json:"nm_uuid" schema:"pattern=^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})?$"`
	// Name is NetworkManager's connection name.
	Name string `json:"name" schema:"maxLength=256"`
	// SSID is the Wi-Fi name, made valid UTF-8 (bytes that are not are
	// replaced).
	SSID       string `json:"ssid" schema:"maxLength=128"`
	BSSID      string `json:"bssid" schema:"pattern=^([0-9a-f]{2}(:[0-9a-f]{2}){5})?$"`
	GatewayMAC string `json:"gateway_mac" schema:"pattern=^([0-9a-f]{2}(:[0-9a-f]{2}){5})?$"`
	Kind       string `json:"kind" schema:"enum=|wifi|ethernet|usb-tether|mobile|other"`
	Interface  string `json:"interface" schema:"pattern=^[A-Za-z0-9._@-]{0,15}$"`
	// NMMetered is NetworkManager's own verdict for the device.
	NMMetered string `json:"nm_metered" schema:"enum=|unknown|yes|no|guess-yes|guess-no"`
	// Policy is the user's choice for this network.
	Policy string `json:"policy" schema:"enum=|auto|always|never|watch"`
	// Metered is the result: Policy, or NMMetered when Policy is auto.
	Metered bool `json:"metered"`
	// Active says Hissa counts and applies the profile here: metered, or
	// policy watch.
	Active bool `json:"active"`
	// Since is when this network became the current one (RFC 3339).
	Since string `json:"since" schema:"pattern=^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+(Z|[+-][0-9:]+))?$"`
}

// AppCounters is one app's traffic on the metered interface since the
// session started.
type AppCounters struct {
	Key  string `json:"key" schema:"pattern=^(unknown|(desktop|flatpak|snap|unit|docker|cmd):[A-Za-z0-9][A-Za-z0-9._@+-]{0,119})$"`
	Kind string `json:"kind" schema:"enum=desktop|flatpak|snap|unit|docker|cmd|unknown"`
	// Name is a display name derived from the key; Hearth may know a
	// better one (a container's name).
	Name string `json:"name" schema:"maxLength=128"`
	In   int64  `json:"in" schema:"minimum=0"`
	Out  int64  `json:"out" schema:"minimum=0"`
	// Scopes is how many live cgroups map to this app.
	Scopes int `json:"scopes" schema:"minimum=0"`
	// Action is what the current profile does with the app.
	Action string `json:"action" schema:"enum=allow|block|throttle|essential"`
	// Blocked is the bytes it tried to send and could not; they never
	// reached the network and are in neither In nor Out.
	Blocked int64 `json:"blocked" schema:"minimum=0"`
	// Day and Cycle are its bytes both ways on this network today and in
	// the billing cycle, over every session.
	Day   int64 `json:"day,omitempty" schema:"minimum=0"`
	Cycle int64 `json:"cycle,omitempty" schema:"minimum=0"`
	// Capped is the period whose cap blocks it now.
	Capped string `json:"capped,omitempty" schema:"enum=session|day|cycle"`
	// Once: the action was chosen for this session only.
	Once bool `json:"once,omitempty"`
}

// Rule is one app's entry in a profile.
type Rule struct {
	Key    string `json:"key" schema:"pattern=^(unknown|(desktop|flatpak|snap|unit|docker|cmd):[A-Za-z0-9][A-Za-z0-9._@+-]{0,119})$"`
	Action string `json:"action" schema:"enum=allow|block|throttle"`
	// RateKB is the throttle's kilobytes per second.
	RateKB int64 `json:"rate_kb,omitempty" schema:"minimum=0"`
	// Caps in megabytes, both ways together; 0 is no cap. A reached cap
	// blocks the app until the period ends.
	SessionMB int64 `json:"session_mb,omitempty" schema:"minimum=0"`
	DayMB     int64 `json:"day_mb,omitempty" schema:"minimum=0"`
	CycleMB   int64 `json:"cycle_mb,omitempty" schema:"minimum=0"`
}

// Plan is a network's data plan. It outlives the network's profile.
type Plan struct {
	// StartDay is the day of the month a billing cycle starts, 1 to 31
	// (a shorter month starts it on its last day).
	StartDay int64 `json:"start_day" schema:"minimum=1"`
	// CapMB is the plan's size, both ways, over every app. It only warns.
	CapMB int64 `json:"cap_mb" schema:"minimum=0"`
}

// Profile is what a metered network allows.
type Profile struct {
	// Name is empty for "no profile": everything is allowed.
	Name          string `json:"name" schema:"maxLength=64"`
	DefaultAction string `json:"default_action" schema:"enum=allow|block"`
	FailMode      string `json:"fail_mode" schema:"enum=open|closed"`
	Rules         []Rule `json:"rules"`
	// DeferUpdates holds background updates back while the network is
	// metered.
	DeferUpdates bool `json:"defer_updates"`
}

// SetProfileArgs gives a network its profile; netd keeps it and applies
// it whenever the network is current and metered.
type SetProfileArgs struct {
	NMUUID  string  `json:"nm_uuid" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	Profile Profile `json:"profile"`
	Plan    Plan    `json:"plan"`
}

// SetProfileResult says whether the profile is in force now (false: the
// network is not current or not metered, or Hissa is paused).
type SetProfileResult struct {
	NMUUID  string `json:"nm_uuid" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	Applied bool   `json:"applied"`
}

// SetRuleArgs changes one app in the profile a network already has. Once
// keeps the change to the current session; the profile stays as it is.
type SetRuleArgs struct {
	NMUUID string `json:"nm_uuid" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	Key    string `json:"key" schema:"pattern=^(unknown|(desktop|flatpak|snap|unit|docker|cmd):[A-Za-z0-9][A-Za-z0-9._@+-]{0,119})$"`
	Action string `json:"action" schema:"enum=allow|block|default"`
	Once   bool   `json:"once,omitempty"`
}

// SetRuleResult is SetProfileResult for one rule.
type SetRuleResult struct {
	NMUUID  string `json:"nm_uuid" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	Applied bool   `json:"applied"`
}

// PauseHissaArgs and ResumeHissaArgs: none.
type PauseHissaArgs struct{}
type ResumeHissaArgs struct{}

// PauseResult is the state after PauseHissa or ResumeHissa.
type PauseResult struct {
	Paused bool   `json:"paused"`
	State  string `json:"state" schema:"enum=unmetered|metering|degraded|paused"`
}

// GetStatusArgs is GetStatus's args: none.
type GetStatusArgs struct{}

// GetStatusResult is what the status strip needs.
type GetStatusResult struct {
	Network Network `json:"network"`
	State   string  `json:"state" schema:"enum=unmetered|metering|degraded|paused"`
	// Profile is the current network's profile name, empty for none.
	Profile string `json:"profile" schema:"maxLength=64"`
	// Paused stays until ResumeHissa, across networks and restarts.
	Paused bool `json:"paused"`
	// Reason explains a degraded state, or why NetworkManager is unknown.
	Reason string `json:"reason" schema:"maxLength=256"`
	// NetworkManager is false when netd cannot reach NetworkManager.
	NetworkManager bool `json:"network_manager"`
	TablePresent   bool `json:"table_present"`
	// SessionStartedAt is when the current metered session began; empty
	// while unmetered.
	SessionStartedAt string `json:"session_started_at" schema:"pattern=^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+(Z|[+-][0-9:]+))?$"`
	In               int64  `json:"in" schema:"minimum=0"`
	Out              int64  `json:"out" schema:"minimum=0"`
}

// ListAppsArgs is ListApps's args: none.
type ListAppsArgs struct{}

// ListAppsResult is every app with live counters in this session.
type ListAppsResult struct {
	SessionStartedAt string        `json:"session_started_at" schema:"pattern=^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+(Z|[+-][0-9:]+))?$"`
	Apps             []AppCounters `json:"apps"`
}

// SubscribeArgs is Subscribe's args: none.
type SubscribeArgs struct{}

// SubscribeResult acknowledges a subscription; the events named follow
// on the same connection until it closes.
type SubscribeResult struct {
	Events []string `json:"events"`
}

// SetNetworkPolicyArgs sets a network's metered policy.
type SetNetworkPolicyArgs struct {
	NMUUID string `json:"nm_uuid" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	Policy string `json:"policy" schema:"enum=auto|always|never|watch"`
}

// SetNetworkPolicyResult is the network after the change (Connected false
// when it is not the current one).
type SetNetworkPolicyResult struct {
	NMUUID string `json:"nm_uuid" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	Policy string `json:"policy" schema:"enum=auto|always|never|watch"`
	// NMUpdated says NetworkManager's connection.metered was set to match.
	NMUpdated bool    `json:"nm_updated"`
	Current   Network `json:"current"`
}

// CountersFlush is sent once a minute while metered, on every network
// change and when netd stops: the session's totals per app (cumulative,
// not deltas), so a lost event loses nothing.
type CountersFlush struct {
	NMUUID           string `json:"nm_uuid" schema:"pattern=^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})?$"`
	SessionStartedAt string `json:"session_started_at" schema:"pattern=^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+(Z|[+-][0-9:]+))?$"`
	At               string `json:"at" schema:"pattern=^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+(Z|[+-][0-9:]+))?$"`
	Reason           string `json:"reason" schema:"enum=minute|network_change|pause|stop|subscribe|rule"`
	Ended            bool   `json:"ended"`
	// Cycle is the network's bytes in the billing cycle that began on
	// CycleStart (YYYY-MM-DD, local time).
	Cycle      int64         `json:"cycle" schema:"minimum=0"`
	CycleStart string        `json:"cycle_start" schema:"pattern=^([0-9]{4}-[0-9]{2}-[0-9]{2})?$"`
	Apps       []AppCounters `json:"apps"`
}

// CapEvent is sent when an app, or the network's plan (empty key), comes
// near a cap or reaches it. netd may send one again after a restart.
type CapEvent struct {
	NMUUID string `json:"nm_uuid" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	Key    string `json:"key" schema:"pattern=^(|unknown|(desktop|flatpak|snap|unit|docker|cmd):[A-Za-z0-9][A-Za-z0-9._@+-]{0,119})$"`
	Name   string `json:"name" schema:"maxLength=128"`
	Period string `json:"period" schema:"enum=session|day|cycle"`
	// Since is when the period began: a session's time, or a date.
	Since string `json:"since" schema:"maxLength=40"`
	Level string `json:"level" schema:"enum=near|reached"`
	Used  int64  `json:"used" schema:"minimum=0"`
	CapMB int64  `json:"cap_mb" schema:"minimum=1"`
}

// AppBlocked is sent the first time in a session that an app without a
// rule of its own is stopped by the profile's default.
type AppBlocked struct {
	NMUUID           string `json:"nm_uuid" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	SessionStartedAt string `json:"session_started_at" schema:"maxLength=40"`
	Key              string `json:"key" schema:"pattern=^(unknown|(desktop|flatpak|snap|unit|docker|cmd):[A-Za-z0-9][A-Za-z0-9._@+-]{0,119})$"`
	Kind             string `json:"kind" schema:"enum=desktop|flatpak|snap|unit|docker|cmd|unknown"`
	Name             string `json:"name" schema:"maxLength=128"`
}

// NetworkChanged is sent when the current network, its metered result or
// netd's state changes.
type NetworkChanged struct {
	Network Network `json:"network"`
	State   string  `json:"state" schema:"enum=unmetered|metering|degraded|paused"`
	Profile string  `json:"profile" schema:"maxLength=64"`
	Paused  bool    `json:"paused"`
	Reason  string  `json:"reason" schema:"maxLength=256"`
}

// Sources of background downloads that can wait (DeferChanged).
const (
	SourceApt      = "apt"
	SourceSnap     = "snap"
	SourceSoftware = "software" // PackageKit and Flatpak's system helper
	SourceDocker   = "docker"
)

// States of a source.
const (
	DeferHeld   = "held"
	DeferFree   = "free"   // allowed by a rule, or for this session
	DeferNone   = "none"   // nothing to hold: not installed, or turned off
	DeferFailed = "failed" // could not be held or released; tried again
)

// DeferSource is one source and what happens to it.
type DeferSource struct {
	Source string `json:"source" schema:"enum=apt|snap|software|docker"`
	State  string `json:"state" schema:"enum=held|free|none|failed"`
}

// DeferChanged is sent when background updates begin to wait or no longer
// do, and when a source's state changes. Active false lists only sources
// that could not be released.
type DeferChanged struct {
	Active  bool          `json:"active"`
	NMUUID  string        `json:"nm_uuid" schema:"pattern=^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})?$"`
	Sources []DeferSource `json:"sources"`
}

// UnitSeen is sent the first time an app key appears in a session.
type UnitSeen struct {
	Key  string `json:"key" schema:"pattern=^(unknown|(desktop|flatpak|snap|unit|docker|cmd):[A-Za-z0-9][A-Za-z0-9._@+-]{0,119})$"`
	Kind string `json:"kind" schema:"enum=desktop|flatpak|snap|unit|docker|cmd|unknown"`
	Name string `json:"name" schema:"maxLength=128"`
}

// EventType is one entry of the closed event list.
type EventType struct {
	Name    string
	Helpers []string
	Doc     string
	Data    any
}

// Events is the closed list of events a helper may send after Subscribe.
var Events = []EventType{
	{Name: "AppBlocked", Helpers: []string{Netd}, Doc: "An app without a rule was stopped by the profile's default.", Data: AppBlocked{}},
	{Name: "CapEvent", Helpers: []string{Netd}, Doc: "A cap is near or reached.", Data: CapEvent{}},
	{Name: "CountersFlush", Helpers: []string{Netd}, Doc: "Per-app session totals while metered.", Data: CountersFlush{}},
	{Name: "DeferChanged", Helpers: []string{Netd}, Doc: "Background updates wait, or no longer do.", Data: DeferChanged{}},
	{Name: "NetworkChanged", Helpers: []string{Netd}, Doc: "The current network or netd's state changed.", Data: NetworkChanged{}},
	{Name: "UnitSeen", Helpers: []string{Netd}, Doc: "An app key appeared for the first time this session.", Data: UnitSeen{}},
}

// LookupEvent returns the event named name that helper may send.
func LookupEvent(helper, name string) (EventType, bool) {
	for _, e := range Events {
		if e.Name == name {
			for _, h := range e.Helpers {
				if h == helper {
					return e, true
				}
			}
		}
	}
	return EventType{}, false
}

// EventNames lists helper's events.
func EventNames(helper string) []string {
	var out []string
	for _, e := range Events {
		if _, ok := LookupEvent(helper, e.Name); ok {
			out = append(out, e.Name)
		}
	}
	return out
}
