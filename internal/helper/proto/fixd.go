package proto

import "slices"

// Tabib's commands on hearth-fixd (spec 8.1). Every type here is part of the protocol: the schema generator
// reflects on it and the committed schemas are checked for drift.

// Automatic probes (spec 5.7).
const (
	ProbeBrightness  = "brightness"
	ProbeCamera      = "camera"
	ProbeTouchpad    = "touchpad"
	ProbeFingerprint = "fingerprint"
	ProbeWireless    = "wireless"
	ProbeBattery     = "battery"
	ProbeDrivers     = "drivers"
	ProbeFirmware    = "firmware"
)

// Guided probes (spec 5.7, Phase 6): the user takes part. hearth-fixd runs
// those that need a device or root; hearthd runs the others as the user.
const (
	ProbeBrightnessSet    = "brightness_set"
	ProbeBrightnessKeys   = "brightness_keys"
	ProbeTouchpadUse      = "touchpad_use"
	ProbeMicrophone       = "microphone"
	ProbeCameraFrame      = "camera_frame"
	ProbeFingerprintTouch = "fingerprint_touch"
	ProbeSleep            = "sleep"
)

// GuidedProbes lists them in the order the page offers them.
var GuidedProbes = []string{
	ProbeBrightnessSet, ProbeBrightnessKeys, ProbeTouchpadUse, ProbeMicrophone,
	ProbeCameraFrame, ProbeFingerprintTouch, ProbeSleep,
}

// HearthProbes are the guided probes hearthd runs itself.
var HearthProbes = []string{ProbeBrightnessSet, ProbeMicrophone, ProbeFingerprintTouch}

// Asked reports whether hearthd knows a probe's outcome and hearth-fixd
// does not: hearthd ran it, or the user answered a question about it.
func Asked(probe string) bool {
	return slices.Contains(HearthProbes, probe) || probe == ProbeCameraFrame
}

// HelperProbes is every probe hearth-fixd runs.
func HelperProbes() []string {
	out := slices.Clone(Probes)
	for _, p := range GuidedProbes {
		if !slices.Contains(HearthProbes, p) {
			out = append(out, p)
		}
	}
	return out
}

// Probes lists every automatic probe, in the order a full run uses.
var Probes = []string{
	ProbeBrightness, ProbeCamera, ProbeTouchpad, ProbeFingerprint,
	ProbeWireless, ProbeBattery, ProbeDrivers, ProbeFirmware,
}

// Probe results (spec section 7, tabib_results.status).
const (
	StatusPass      = "pass"
	StatusFail      = "fail"
	StatusPartial   = "partial"    // works, with something to look at
	StatusSkipped   = "skipped"    // nothing to test on this machine
	StatusNeedsUser = "needs_user" // only the user can tell whether it worked
)

// Finding levels.
const (
	LevelInfo = "info"
	LevelWarn = "warn"
	LevelFail = "fail"
)

// GetMachineArgs is GetMachine's args: none.
type GetMachineArgs struct{}

// GPU is one display controller.
type GPU struct {
	// ID is the PCI vendor and device id.
	ID     string `json:"id" schema:"pattern=^[0-9a-f]{4}:[0-9a-f]{4}$"`
	Name   string `json:"name" schema:"maxLength=200"`
	Driver string `json:"driver" schema:"maxLength=64"`
}

// GetMachineResult is the machine fingerprint. It never carries a serial
// number, UUID, MAC address, hostname or user name; fields the firmware
// leaves unset are empty.
type GetMachineResult struct {
	// MachineHash is an HMAC of the model fields under a random salt that
	// stays on this machine: stable here, meaningless elsewhere.
	MachineHash    string `json:"machine_hash" schema:"pattern=^[0-9a-f]{64}$"`
	SysVendor      string `json:"sys_vendor" schema:"maxLength=200"`
	ProductName    string `json:"product_name" schema:"maxLength=200"`
	ProductVersion string `json:"product_version" schema:"maxLength=200"`
	BoardName      string `json:"board_name" schema:"maxLength=200"`
	BIOSVersion    string `json:"bios_version" schema:"maxLength=200"`
	BIOSDate       string `json:"bios_date" schema:"maxLength=200"`
	Laptop         bool   `json:"laptop"`
	CPU            string `json:"cpu" schema:"maxLength=200"`
	Threads        int    `json:"threads" schema:"minimum=0"`
	GPUs           []GPU  `json:"gpus"`
	Kernel         string `json:"kernel" schema:"maxLength=200"`
	// OS is os-release's PRETTY_NAME; OSID and OSVersion are ID and
	// VERSION_ID, which recipes match on.
	OS        string `json:"os" schema:"maxLength=200"`
	OSID      string `json:"os_id" schema:"maxLength=200"`
	OSVersion string `json:"os_version" schema:"maxLength=200"`
}

// RunProbeArgs names the probe. A guided one waits for the user, for up
// to a minute; sleep suspends the machine.
type RunProbeArgs struct {
	Probe string `json:"probe" schema:"enum=brightness|camera|touchpad|fingerprint|wireless|battery|drivers|firmware|brightness_keys|touchpad_use|camera_frame|sleep"`
}

// Finding is one conclusion. Code is a stable key the UI translates;
// Subject is what it is about (a device, a file), as the system names it.
type Finding struct {
	Code    string `json:"code" schema:"pattern=^[a-z][a-z0-9_]{0,63}$"`
	Level   string `json:"level" schema:"enum=info|warn|fail"`
	Subject string `json:"subject" schema:"maxLength=300"`
	// Package is a Debian package likely to help, or empty.
	Package string `json:"package" schema:"pattern=^([a-z0-9][a-z0-9+.-]{1,99})?$"`
}

// Fact is one value read from the system.
type Fact struct {
	Key   string `json:"key" schema:"pattern=^[a-z][a-z0-9_]{0,63}$"`
	Value string `json:"value" schema:"maxLength=300"`
}

// Item is one device or service the probe looked at.
type Item struct {
	Name  string `json:"name" schema:"maxLength=300"`
	Facts []Fact `json:"facts"`
}

// Evidence is why a probe has its status.
type Evidence struct {
	Findings []Finding `json:"findings"`
	Items    []Item    `json:"items"`
	// Log holds the matching kernel log lines of this boot, with
	// addresses, serial numbers and the hostname removed.
	Log []string `json:"log"`
}

// RunProbeResult is one probe's outcome.
type RunProbeResult struct {
	Probe    string   `json:"probe" schema:"enum=brightness|camera|touchpad|fingerprint|wireless|battery|drivers|firmware|brightness_keys|touchpad_use|camera_frame|sleep"`
	Status   string   `json:"status" schema:"enum=pass|fail|partial|skipped|needs_user"`
	Evidence Evidence `json:"evidence"`
	// Image is camera_frame's picture, a base64 JPEG. It is never stored.
	Image string `json:"image,omitempty" schema:"maxLength=48000"`
}
