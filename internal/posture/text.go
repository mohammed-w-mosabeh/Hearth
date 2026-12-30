package posture

import "strings"

// checkNames and texts are the English strings for exports (reports);
// the UI has its own in en.json ("security.check.<id>", "security.f.<code>").
var checkNames = map[string]string{
	CheckListeners:  "Listeners on every address",
	CheckFirewall:   "Firewall",
	CheckSSH:        "SSH server",
	CheckUpdates:    "Security updates",
	CheckUnattended: "Automatic updates",
	CheckRestart:    "Restart needed",
	CheckCVEs:       "Known vulnerabilities (debsecan)",
	CheckContainers: "Containers",
	CheckPath:       "Programs in PATH",
	CheckPublished:  "Published on the internet (Tailscale Funnel)",
}

var texts = map[string]string{
	"firewall.active":         "Active: {s}",
	"firewall.inactive":       "Installed but not active: {s}",
	"firewall.none":           "No firewall is active",
	"listener.exposed":        "{s} listens on every address",
	"ssh.active":              "Running, port {s}",
	"ssh.inactive":            "Installed, not running",
	"ssh.root_login":          "root may log in with a password (PermitRootLogin {s})",
	"ssh.empty_passwords":     "Accounts with empty passwords may log in",
	"ssh.password_auth":       "Password logins are allowed",
	"ssh.kbd_interactive":     "Keyboard-interactive logins are allowed",
	"ssh.unreadable":          "Some configuration files could not be read",
	"ssh.match":               "Match blocks change these settings for some clients",
	"updates.security":        "{s} security updates are waiting",
	"updates.other":           "{s} other updates are waiting",
	"unattended.active":       "On; last run {s}",
	"unattended.never":        "On, but it has not run yet",
	"unattended.stale":        "On, but it last ran on {s}",
	"unattended.off":          "unattended-upgrades is installed but turned off",
	"unattended.no_lists":     "Package lists are not refreshed automatically, so no new updates are found",
	"unattended.no_timer":     "{s} is not active, so it does not run",
	"unattended.no_tool":      "unattended-upgrades is not installed: updates wait for you",
	"restart.reboot":          "This machine asks for a restart",
	"restart.kernel":          "A newer kernel is installed: {s}",
	"restart.services":        "{s} services still run old libraries",
	"restart.sessions":        "{s} sessions still run old libraries",
	"restart.no_tool":         "Install needrestart to see which services still run old libraries",
	"restart.scan_failed":     "The check for old libraries failed",
	"restart.scanning":        "Still checking for old libraries",
	"cves.not_installed":      "debsecan is not installed",
	"cves.not_run":            "Not checked yet",
	"cves.fixed":              "{s} vulnerabilities have a fix available",
	"cves.open":               "{s} vulnerabilities have no fix yet",
	"container.risky":         "{s} could take over the host",
	"container.risky_stopped": "{s} (stopped) could take over the host when started",
	"app.danger":              "The app {s} runs with danger flags",
	"app.exposed":             "The app {s} is reachable from the network",
	"published.off":           "Tailscale does not run here",
	"published.funnel":        "Anybody on the internet can open {s}",
	"path.world":              "{s} is writable by anyone",
	"path.world_file":         "{s} is writable by anyone",
	"path.owner":              "{s} belongs to another user",
	"path.owner_file":         "{s} belongs to another user",
	"path.relative":           "PATH has the relative entry {s}",
	"path.truncated":          "Only the first {s} are listed",
}

// CheckName is a check's English name.
func CheckName(id string) string {
	if n, ok := checkNames[id]; ok {
		return n
	}
	return id
}

// Text is a finding in English, with its details after a colon.
func Text(f Finding) string {
	t, ok := texts[f.Code]
	if !ok {
		t = f.Code + " {s}"
	}
	t = strings.TrimSpace(strings.ReplaceAll(t, "{s}", f.Subject))
	if len(f.Details) > 0 {
		t += ": " + strings.Join(f.Details, ", ")
	}
	return t
}
