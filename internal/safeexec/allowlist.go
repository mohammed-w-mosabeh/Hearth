package safeexec

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/stacks/backup"
	"github.com/mohammed-w-mosabeh/hearth/internal/uninstall/rules"
)

// desktopEnv is what a browser needs from the user's session.
var desktopEnv = []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS",
	"XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "XDG_DATA_HOME", "XDG_DATA_DIRS", "XDG_CONFIG_HOME", "XDG_CONFIG_DIRS",
	"DESKTOP_SESSION", "BROWSER", "HOME"}

// allowlist is the complete set of programs Hearth may run. Adding an entry
// needs a validator that accepts only the argument shapes the caller uses.
var allowlist = map[string]Spec{
	// xdg-open and gio open <URL>: the fallbacks when no desktop portal
	// answers (package launcher), for Hearth's own link and for hearth open. Both go through Start, so
	// the browser outlives hearthd open. Never from inside hearthd.service,
	// whose sandbox the browser would inherit.
	"xdg-open": {
		Paths:    []string{"/usr/bin/xdg-open"},
		Validate: exactly(LinkURL),
		Env:      desktopEnv,
	},
	"gio-open": {
		Paths:    []string{"/usr/bin/gio"},
		Validate: exactly(Literal("open"), LinkURL),
		Env:      desktopEnv,
	},
	// nvidia-smi with one fixed query (collect/gpu.go): NVIDIA exposes no
	// usable sysfs metrics, and NVML would need cgo.
	"nvidia-smi": {
		Paths: []string{"/usr/bin/nvidia-smi"},
		Validate: exactly(
			Literal("--query-gpu=pci.bus_id,name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw"),
			Literal("--format=csv,noheader,nounits"),
		),
		Timeout: 2 * time.Second,
	},
	// trivy scanning one image for known vulnerabilities (optional, if
	// installed; Docker images page). One fixed shape: vulnerabilities
	// only, quiet, TrivyTemplate output, the cache under Hearth's data
	// directory (hearthd's home is read-only), then the image.
	"trivy-image": {
		Paths: []string{"/usr/bin/trivy", "/usr/local/bin/trivy"},
		Validate: exactly(
			Literal("image"), Literal("--quiet"), Literal("--scanners=vuln"), Literal("--timeout=9m"),
			Literal("--format=template"), Literal("--template="+TrivyTemplate), TrivyCacheDir, ImageRef,
		),
		Env:     []string{"HOME", "XDG_RUNTIME_DIR"},
		Timeout: 10 * time.Minute,
	},
	// debsecan listing the CVEs that affect the installed packages
	// (optional, if installed; Security page, only when the user asks:
	// it fetches the Debian security tracker's data, SECURITY S21c). One
	// shape: this release's suite, the one-line-per-CVE summary.
	"debsecan": {
		Paths:    []string{"/usr/bin/debsecan"},
		Validate: exactly(Literal("--suite"), DebianSuite, Literal("--format"), Literal("summary")),
		Env:      []string{"HOME"},
		Timeout:  2 * time.Minute,
	},
	// apt-config reading the two automatic-update settings (Security page,
	// SECURITY S21e). `shell` returns only these keys; `dump` would also
	// hand over any proxy credentials.
	// gsettings reading or writing one GNOME session setting a mode changes
	// (ROADMAP 10.3): the wallpaper and Do Not Disturb. Only the keys of
	// GSettingsKeys, each value of its own shape. Writes go to dconf's
	// service over the session bus, outside hearthd's sandbox.
	"gsettings-get": {
		Paths:    []string{"/usr/bin/gsettings"},
		Validate: gsettingsArgs(false),
		Env:      gsettingsEnv,
		Timeout:  5 * time.Second,
	},
	"gsettings-set": {
		Paths:    []string{"/usr/bin/gsettings"},
		Validate: gsettingsArgs(true),
		Env:      gsettingsEnv,
		Timeout:  5 * time.Second,
	},
	"apt-config-periodic": {
		Paths: []string{"/usr/bin/apt-config"},
		Validate: exactly(Literal("shell"), Literal("U"), Literal("APT::Periodic::Unattended-Upgrade"),
			Literal("L"), Literal("APT::Periodic::Update-Package-Lists")),
		Timeout: 5 * time.Second,
	},
	// docker compose config, rendering one project as the user: it reads the
	// project's files and needs no daemon. Run by hearthd; what it prints goes
	// to the broker as untrusted input (SECURITY S16h). The output is bounded
	// by the rendering's own limit there. Remote include and extends
	// (git and OCI) are switched off: with them on, rendering fetches from
	// the network. The process environment wins over the project's .env,
	// so the project cannot switch them back on (checked on Compose v5.6).
	"docker-compose-config": {
		Paths:    []string{"/usr/bin/docker"},
		Validate: composeConfigArgs,
		Env:      []string{"HOME"},
		SetEnv:   []string{"COMPOSE_EXPERIMENTAL_GIT_REMOTE=0", "COMPOSE_EXPERIMENTAL_OCI_REMOTE=0"},
		Timeout:  20 * time.Second,
	},
	"trivy-version": {
		Paths:    []string{"/usr/bin/trivy", "/usr/local/bin/trivy"},
		Validate: exactly(Literal("--version")),
		Timeout:  5 * time.Second,
	},
	// apt-mark hold|unhold <package[:arch]>, run by hearth-broker as root
	// (broker pkg.hold, after polkit). PackageKit has no hold.
	"apt-mark-hold": {
		Paths:    []string{"/usr/bin/apt-mark"},
		Validate: exactly(OneOf("hold", "unhold"), DebPackageArch),
		Timeout:  30 * time.Second,
	},
	// apt-get simulating autoremove, alone or with the packages to remove,
	// as the user (Uninstall completely, SECURITY S16k): -s changes
	// nothing and needs no root, Debug::NoLocking takes no lock, and no
	// package cache is written. The C
	// locale keeps the "Remv" lines parseable. Names are validated and
	// can never start with "-".
	"apt-get-simulate": {
		Paths:    []string{"/usr/bin/apt-get"},
		Validate: AptSimulateArgs,
		SetEnv:   []string{"LANG=C", "LC_ALL=C", "LANGUAGE=C"},
		Timeout:  2 * time.Minute,
	},
	// apt-cache madison: the versions apt can install of up to 64 packages,
	// as the user, so a restore can reinstall the version an uninstall
	// removed (SECURITY S16l). Read-only; no cache written.
	"apt-cache-madison": {
		Paths:    []string{"/usr/bin/apt-cache"},
		Validate: AptMadisonArgs,
		SetEnv:   []string{"LANG=C", "LC_ALL=C", "LANGUAGE=C"},
		Timeout:  time.Minute,
	},
	// Tabib's fixes, run by hearth-fixd and hearth-tabib as root (SECURITY
	// S26). systemctl starts one of the package's fixed units, which do
	// the work outside the helper's sandbox; as root it needs no message
	// bus, so an undo works from a rescue shell.
	"hearth-fix-unit": {
		Paths:    []string{"/usr/bin/systemctl", "/bin/systemctl"},
		Validate: FixUnitArgs,
		Timeout:  20 * time.Minute,
	},
	// What Git knows of a repository (Fusha, SECURITY S16m). It runs as the
	// user in a folder that may be a stranger's repository, so nothing that
	// its own settings could start is left on: no command that compares
	// contents is used either, since those run the repository's filters.
	"rclone-remotes": {Paths: []string{"/usr/bin/rclone"}, Validate: exactly(Literal("listremotes")), Env: []string{"HOME", "XDG_CONFIG_HOME"}},
	"git-tracked":    gitSpec(GitTracked),
	"git-commit":     gitSpec(GitCommit),
	"git-staged":     gitSpec(GitStaged),
	"git-index":      gitSpec(GitIndex),
	"git-new":        gitSpec(GitNew),
	// apt-cache policy of one package, or of the sources; and apt-get -s,
	// which changes nothing.
	"apt-cache-policy": {
		Paths:    []string{"/usr/bin/apt-cache"},
		Validate: AptPolicyArgs,
		SetEnv:   []string{"LANG=C", "LC_ALL=C", "LANGUAGE=C"},
		Timeout:  time.Minute,
	},
	"apt-get-dry-run": {
		Paths:    []string{"/usr/bin/apt-get"},
		Validate: AptDryRunArgs,
		SetEnv:   []string{"LANG=C", "LC_ALL=C", "LANGUAGE=C"},
		Timeout:  2 * time.Minute,
	},
	// smartctl reading one whole disk's report as JSON, or starting one of
	// its self-tests, run by hearth-broker as root (SECURITY S16f). -n
	// standby: a read never spins up a sleeping disk.
	"smartctl-read": {
		Paths:    []string{"/usr/sbin/smartctl"},
		Validate: exactly(Literal("-j"), Literal("-a"), Literal("-n"), Literal("standby"), WholeDisk),
		Timeout:  20 * time.Second,
	},
	"smartctl-test": {
		Paths:    []string{"/usr/sbin/smartctl"},
		Validate: exactly(Literal("-j"), Literal("-t"), OneOf("short", "long"), WholeDisk),
		Timeout:  20 * time.Second,
	},
	// journalctl --vacuum-size or --vacuum-time, run by hearth-broker as root
	// (space.journal_vacuum, after polkit, SECURITY S16r).
	"journal-vacuum": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: exactly(VacuumArg),
		Timeout:  2 * time.Minute,
	},
	// apropos listing every man page of sections 1, 8 and 6 with its
	// one-line summary (Tools page descriptions; tools are never run).
	"apropos-all": {
		Paths:    []string{"/usr/bin/apropos"},
		Validate: exactly(Literal("-s"), Literal("1:8:6"), Literal("-l"), Literal(".")),
		Timeout:  15 * time.Second,
	},
	// man showing one listed tool's page as plain text (Tools page).
	"man-page": {
		Paths:    []string{"/usr/bin/man"},
		Validate: exactly(Literal("-P"), Literal("cat"), Literal("--"), ProgramName),
		Timeout:  10 * time.Second,
	},
	// systemd-analyze checking a schedule and listing its next runs
	// (Scheduler form). Pure computation, nothing is changed.
	"calendar-check": {
		Paths:    []string{"/usr/bin/systemd-analyze"},
		Validate: exactly(Literal("calendar"), Literal("--iterations=5"), Literal("--"), CalendarExpr),
		Timeout:  5 * time.Second,
	},
	// The elapses of a calendar expression after a past base time: the
	// automations dry run replays a schedule over the last 7 days (ROADMAP
	// 12.8). Fixed iterations; the base time is digits only.
	"calendar-past": {
		Paths:    []string{"/usr/bin/systemd-analyze"},
		Validate: exactly(Literal("calendar"), BaseTime, Literal("--iterations="+strconv.Itoa(CalendarPastIterations)), Literal("--"), CalendarExpr),
		Timeout:  5 * time.Second,
	},
	"timespan-check": {
		Paths:    []string{"/usr/bin/systemd-analyze"},
		Validate: exactly(Literal("timespan"), Literal("--"), TimeSpan),
		Timeout:  5 * time.Second,
	},
	// journalctl reading a scheduled job's recent runs (Scheduler
	// history): fixed fields and line count, one hearth-job's matches.
	"journalctl-job": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: jobJournalArgs,
		Timeout:  5 * time.Second,
	},
	// journalctl reading one unit's recent entries as JSON (services
	// journal viewer). Only the shape journalArgs accepts.
	"journalctl-unit": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: journalArgs,
		Timeout:  5 * time.Second,
	},
	// journalctl reading the whole journal, newest first (Journal page).
	// Only the shape journalQueryArgs accepts.
	"journalctl-query": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: journalQueryArgs,
		Timeout:  10 * time.Second,
	},
	// journalctl reading this boot's kernel messages, text only (Tabib's
	// probes in hearth-fixd, SECURITY S26). Wholly fixed; without -o cat
	// each line would carry the hostname.
	"journalctl-kernel": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: exactly(Literal("-k"), Literal("-b"), Literal("-q"), Literal("-o"), Literal("cat"), Literal("--no-pager")),
		Timeout:  15 * time.Second,
	},
	// journalctl for crashes and out-of-memory kills (Journal page). Fixed
	// but for the start time; CrashArgs never asks for a crash's message,
	// command line or environment, which can hold secrets (S19).
	"journalctl-crashes": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: journalFixed(crashFlags, "MESSAGE_ID="+coredumpMessageID),
		Timeout:  10 * time.Second,
	},
	"journalctl-oom": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: journalFixed(oomFlags, "_TRANSPORT=kernel"),
		Timeout:  10 * time.Second,
	},
	// journalctl for the times the machine slept (Settings page).
	"journalctl-sleep": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: journalFixed(sleepFlags, "MESSAGE_ID="+SleepEnteredID, "MESSAGE_ID="+SleepLeftID),
		Timeout:  10 * time.Second,
	},
	// journalctl for SSH logins (Security page). Only root's sshd entries:
	// _UID is set by the journal, so a user cannot forge one with logger.
	"journalctl-ssh": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: journalFixed(sshFlags, sshMatches...),
		Timeout:  10 * time.Second,
	},
	// journalctl listing the boots it has logs of (Journal page).
	"journalctl-boots": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: exactly(Literal("--list-boots"), Literal("--output=json"), Literal("--no-pager")),
		Timeout:  5 * time.Second,
	},
	// systemd-analyze on the last boot (Journal page): times, the units
	// by how long they took, the chain that held the boot up. Read-only.
	"analyze-time": {
		Paths:    []string{"/usr/bin/systemd-analyze"},
		Validate: exactly(Literal("time"), Literal("--no-pager")),
		Timeout:  15 * time.Second,
	},
	"analyze-blame": {
		Paths:    []string{"/usr/bin/systemd-analyze"},
		Validate: exactly(Literal("blame"), Literal("--no-pager")),
		Timeout:  15 * time.Second,
	},
	"analyze-chain": {
		Paths:    []string{"/usr/bin/systemd-analyze"},
		Validate: exactly(Literal("critical-chain"), Literal("--no-pager")),
		Timeout:  15 * time.Second,
	},
	// The programs that check a file of /etc before an undo puts it in place
	// (config history, SECURITY S29). They run in hearth-config-check.service
	// on a copy of /etc that only that unit sees.
	"etc-visudo": {
		Paths: []string{"/usr/sbin/visudo"}, Validate: exactly(Literal("-c")), SetEnv: plainC, Timeout: time.Minute,
	},
	"etc-sshd": {
		Paths: []string{"/usr/sbin/sshd"}, Validate: exactly(Literal("-t")), SetEnv: plainC, Timeout: time.Minute,
	},
	"etc-findmnt": {
		Paths: []string{"/usr/bin/findmnt"}, Validate: exactly(Literal("--verify")), SetEnv: plainC, Timeout: time.Minute,
	},
	"etc-nginx": {
		Paths: []string{"/usr/sbin/nginx"}, Validate: exactly(Literal("-t")), SetEnv: plainC, Timeout: time.Minute,
	},
	"etc-apache": {
		Paths: []string{"/usr/sbin/apache2ctl"}, Validate: exactly(Literal("configtest")), SetEnv: plainC, Timeout: time.Minute,
	},
	"etc-testparm": {
		Paths: []string{"/usr/bin/testparm"}, Validate: exactly(Literal("-s")), SetEnv: plainC, Timeout: time.Minute,
	},
	"etc-units": {
		Paths:    []string{"/usr/bin/systemd-analyze"},
		Validate: exactly(Literal("--man=no"), Literal("--recursive-errors=no"), Literal("verify"), unitFile),
		SetEnv:   plainC, Timeout: time.Minute,
	},
	// Updates explained (SECURITY S30): apt's simulations, version tables
	// and records, as the user and without a lock.
	"apt-get-plain-upgrade": {
		Paths: []string{"/usr/bin/apt-get"}, Validate: literals(AptPlainUpgrade), SetEnv: plainC, Timeout: 2 * time.Minute, MaxOutput: 8 << 20,
	},
	// Restore points (docs/specs/plus.md C3, SECURITY S31), all in units of
	// root's own. The two downloads end in a folder only that unit sees.
	"points-download": {
		Paths: []string{"/usr/bin/apt-get"}, Validate: pointsDownload, SetEnv: plainC, Dir: PointsFetch, Timeout: 40 * time.Minute, MaxOutput: 8 << 20,
	},
	"points-update": {
		Paths: []string{"/usr/bin/apt-get"}, Validate: exactly(Literal(pointsConf), Literal("-q"), snapshotOption, Literal("update")), SetEnv: plainC, Timeout: 10 * time.Minute, MaxOutput: 8 << 20,
	},
	"points-deb": {
		Paths: []string{"/usr/bin/dpkg-deb"}, Validate: exactly(Literal("-f"), debFile, Literal("Package"), Literal("Version"), Literal("Architecture")), SetEnv: plainC, Timeout: 30 * time.Second,
	},
	"points-simulate": {
		Paths: []string{"/usr/bin/apt-get"}, Validate: rollbackArgs(rollbackDry), SetEnv: plainC, Timeout: 2 * time.Minute, MaxOutput: 8 << 20,
	},
	"points-rollback": {
		Paths: []string{"/usr/bin/apt-get"}, Validate: rollbackArgs(rollbackRun),
		SetEnv: []string{"LANG=C.UTF-8", "LC_ALL=C.UTF-8", "LANGUAGE=C", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l"}, Timeout: time.Hour, MaxOutput: 8 << 20,
	},
	"points-audit": {
		Paths: []string{"/usr/bin/dpkg"}, Validate: exactly(Literal("--audit")), SetEnv: plainC, Timeout: 30 * time.Second,
	},
	"points-auto": {
		Paths: []string{"/usr/bin/apt-mark"}, Validate: prefixed([]string{"auto"}, func(a []string) error { return names(a, DebPackageArch) }), SetEnv: plainC, Timeout: time.Minute,
	},
	"snapper-config": {
		Paths: []string{"/usr/bin/snapper"}, Validate: literals(SnapperConfig), SetEnv: plainC, Timeout: time.Minute,
	},
	"snapper-quiet": {
		Paths: []string{"/usr/bin/snapper"}, Validate: literals(SnapperQuiet), SetEnv: plainC, Timeout: time.Minute,
	},
	"snapper-create": {
		Paths: []string{"/usr/bin/snapper"}, Validate: literals(SnapperCreate), SetEnv: plainC, Timeout: 5 * time.Minute,
	},
	"snapper-delete": {
		Paths:    []string{"/usr/bin/snapper"},
		Validate: prefixed(snapperDelete, func(a []string) error { return exactly(snapNumber)(a) }), SetEnv: plainC, Timeout: 5 * time.Minute,
	},
	"journalctl-tail": {
		Paths: []string{"/usr/bin/journalctl", "/bin/journalctl"}, Validate: unitTail, SetEnv: plainC, Timeout: 10 * time.Second,
	},
	"apt-get-try": {
		Paths: []string{"/usr/bin/apt-get"}, Validate: aptTryArgs, SetEnv: plainC, Timeout: time.Minute, MaxOutput: 8 << 20,
	},
	"apt-cache-policies": {
		Paths: []string{"/usr/bin/apt-cache"}, Validate: aptPoliciesArgs, SetEnv: plainC, Timeout: 2 * time.Minute, MaxOutput: 32 << 20,
	},
	"apt-cache-show": {
		Paths: []string{"/usr/bin/apt-cache"}, Validate: aptShowArgs, SetEnv: plainC, Timeout: time.Minute, MaxOutput: 32 << 20,
	},
	"apt-config-unattended": {
		Paths: []string{"/usr/bin/apt-config"}, Validate: literals(AptUnattended), SetEnv: plainC, Timeout: 5 * time.Second,
	},
	"apt-get-version": {
		Paths: []string{"/usr/bin/apt-get"}, Validate: exactly(Literal("--version")), SetEnv: plainC, Timeout: 5 * time.Second,
	},
	// apt 3.1 and later: why a package is not installed or not newer.
	"apt-why-not": {
		Paths: []string{"/usr/bin/apt"}, Validate: exactly(Literal("why-not"), DebPackageArch), SetEnv: plainC, Timeout: 30 * time.Second,
	},
	// A look at the sources over the network, into a folder of the user's
	// own (updwhy.CheckWorker). The settings file turns off the commands
	// that packages hook into an update.
	"apt-get-check": {
		Paths: []string{"/usr/bin/apt-get"}, Validate: exactly(confOption, Literal("-q"), Literal("update")), SetEnv: plainC, Timeout: 5 * time.Minute, MaxOutput: 8 << 20,
	},
	"apt-cache-check-policies": {
		Paths: []string{"/usr/bin/apt-cache"}, Validate: aptCheckPoliciesArgs, SetEnv: plainC, Timeout: 2 * time.Minute, MaxOutput: 32 << 20,
	},
	// dpkg-deb printing the files of one package, which apt has checked, as a
	// tar archive (config history: what a package shipped). Only with RunTo.
	"dpkg-deb-files": {
		Paths:    []string{"/usr/bin/dpkg-deb"},
		Validate: exactly(Literal("--fsys-tarfile"), debFile),
		SetEnv:   plainC, Timeout: time.Minute,
	},
	// journalctl for when someone was root: the start and end of sessions of
	// sudo, su, pkexec and logins (config history). _EXE is set by the
	// journal, so no other program can write such an entry.
	"journalctl-root": {
		Paths:    []string{"/usr/bin/journalctl", "/bin/journalctl"},
		Validate: journalFixed(rootFlags, rootMatches...),
		Timeout:  10 * time.Second,
	},
	// etckeeper's commits: number, time and first line, nothing else. Its
	// repository is root's own.
	"git-etckeeper": {
		Paths:    []string{"/usr/bin/git"},
		Validate: literals(EtckeeperLog),
		SetEnv:   []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C.UTF-8"},
		Timeout:  15 * time.Second,
	},
	// PipeWire (Settings page, audio): pw-dump lists the graph as JSON;
	// wpctl reads and sets one node's volume and mute, and picks the
	// default device. Node IDs are numbers from pw-dump.
	"pw-dump": {
		Paths:    []string{"/usr/bin/pw-dump"},
		Validate: exactly(Literal("--no-colors")),
		Env:      []string{"XDG_RUNTIME_DIR"},
		Timeout:  5 * time.Second,
	},
	// pw-record: 3 s of the default microphone into a file of our own (the
	// Tabib microphone test). It has no length option, so its time limit
	// ends it.
	"pw-record": {
		Paths: []string{"/usr/bin/pw-record"},
		Validate: exactly(Literal("--rate"), Literal("16000"), Literal("--channels"), Literal("1"),
			Literal("--format"), Literal("s16"), MicRecording),
		Env:     []string{"XDG_RUNTIME_DIR"},
		Timeout: 3500 * time.Millisecond,
	},
	"wpctl-get-volume": {
		Paths:    []string{"/usr/bin/wpctl"},
		Validate: exactly(Literal("get-volume"), PWNodeID),
		Env:      []string{"XDG_RUNTIME_DIR"},
		Timeout:  5 * time.Second,
	},
	"wpctl-set-volume": {
		Paths:    []string{"/usr/bin/wpctl"},
		Validate: exactly(Literal("set-volume"), PWNodeID, Volume),
		Env:      []string{"XDG_RUNTIME_DIR"},
		Timeout:  5 * time.Second,
	},
	"wpctl-set-mute": {
		Paths:    []string{"/usr/bin/wpctl"},
		Validate: exactly(Literal("set-mute"), PWNodeID, OneOf("0", "1")),
		Env:      []string{"XDG_RUNTIME_DIR"},
		Timeout:  5 * time.Second,
	},
	"wpctl-set-default": {
		Paths:    []string{"/usr/bin/wpctl"},
		Validate: exactly(Literal("set-default"), PWNodeID),
		Env:      []string{"XDG_RUNTIME_DIR"},
		Timeout:  5 * time.Second,
	},
	// tar in hearth-backup@ and hearth-restore@ only (SECURITY S12d): the
	// argv package backup builds from the broker's checked plan, compared
	// whole. --zstd runs Debian's zstd; the units have no network.
	"tar-create": {
		Paths:    []string{"/usr/bin/tar", "/bin/tar"},
		Validate: backup.CheckTarCreate,
		Timeout:  backup.UnitTimeout,
	},
	// tar in the uninstall's archive and restore units, run as root by
	// hearth-archive@ and hearth-restore-leftovers@ (SECURITY S16k, S16l):
	// four fixed shapes, the archive under /var/lib/hearth/removed/<op>,
	// one member, a system root or / to work in.
	"leftovers-tar-create": {
		Paths:    []string{"/usr/bin/tar", "/bin/tar"},
		Validate: rules.CheckTarCreate,
		Timeout:  6 * time.Hour,
	},
	"leftovers-tar-list": {
		Paths:    []string{"/usr/bin/tar", "/bin/tar"},
		Validate: rules.CheckTarList,
		Timeout:  time.Hour,
	},
	"leftovers-tar-extract": {
		Paths:    []string{"/usr/bin/tar", "/bin/tar"},
		Validate: rules.CheckTarExtract,
		Timeout:  6 * time.Hour,
	},
	"leftovers-tar-cat": {
		Paths:    []string{"/usr/bin/tar", "/bin/tar"},
		Validate: rules.CheckTarCat,
		Timeout:  time.Minute,
	},
	"tar-extract": {
		Paths:    []string{"/usr/bin/tar", "/bin/tar"},
		Validate: backup.CheckTarExtract,
		Timeout:  backup.UnitTimeout,
	},
}

var pwNodeIDRe = lazyre.New(`^[0-9]{1,9}$`)

// PWNodeID accepts a PipeWire object ID.
func PWNodeID(s string) error {
	if !pwNodeIDRe.MatchString(s) {
		return invalid("not a PipeWire object ID: %q", s)
	}
	return nil
}

var volumeRe = lazyre.New(`^[01]\.[0-9]{2}$`)

// Volume accepts a linear volume from "0.00" to "1.50" (wpctl allows
// boosting above 1.0; Hearth stops at 150%).
func Volume(s string) error {
	if !volumeRe.MatchString(s) || s > "1.50" {
		return invalid("not a volume from 0.00 to 1.50: %q", s)
	}
	return nil
}

// TrivyTemplate prints one vulnerability per line: ID, package,
// installed version, fixed version and severity, tab-separated. The tabs
// and newlines are template escapes: arguments carry no control characters.
const TrivyTemplate = `{{range .}}{{range .Vulnerabilities}}{{.VulnerabilityID}}{{"\t"}}{{.PkgName}}{{"\t"}}{{.InstalledVersion}}{{"\t"}}{{.FixedVersion}}{{"\t"}}{{.Severity}}{{"\n"}}{{end}}{{end}}`

var imageRefRe = lazyre.New(`^(?:sha256:[a-f0-9]{64}|[a-z0-9][a-z0-9._-]*(?::[0-9]{1,5})?(?:/[a-z0-9][a-z0-9._-]*)*(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?)$`)

// debianSuiteRe matches a Debian release codename ("trixie", "sid").
var debianSuiteRe = lazyre.New(`^[a-z]{2,16}$`)

// DebianSuite validates a Debian release codename.
func DebianSuite(s string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if !debianSuiteRe.MatchString(s) {
		return invalid("%q is not a Debian release codename", s)
	}
	return nil
}

// ImageRef validates an image ID or "name[:tag]" reference.
func ImageRef(s string) error {
	if err := baseCheck(s); err != nil {
		return err
	}
	if len(s) > 255 || !imageRefRe.MatchString(s) || strings.Contains(s, "..") {
		return invalid("%q is not an image reference", s)
	}
	return nil
}

// TrivyCacheDir validates --cache-dir=<abs>/hearth/trivy.
func TrivyCacheDir(s string) error {
	dir, ok := strings.CutPrefix(s, "--cache-dir=")
	if !ok || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !strings.HasSuffix(dir, "/hearth/trivy") || strings.ContainsAny(dir, "\x00\n") {
		return invalid("%q is not Hearth's trivy cache", s)
	}
	return nil
}

// JobJournalFixedArgs start every journalctl-job command line.
var JobJournalFixedArgs = []string{"--quiet", "--no-pager", "--output=json",
	"--output-fields=MESSAGE,INVOCATION_ID,USER_INVOCATION_ID,_SYSTEMD_INVOCATION_ID,_TRANSPORT,EXIT_STATUS,JOB_RESULT", "--lines=1000"}

var jobBaseRe = lazyre.New(`^hearth-job-[a-f0-9]{8}$`)

// JobJournalMatches selects a hearth-job's entries (base is its unit name
// without ".service"): the service's own, by cgroup; its manager's
// messages about it; and its output by SyslogIdentifier, which journald
// takes from the stream itself, because a job that exits at once can
// leave lines without unit or invocation fields. Every term pins _UID
// (_PID=1 for the system manager), so no other user can add lines with
// logger -t. A user job's entries are the running user's.
func JobJournalMatches(base string, user bool) []string {
	if user {
		uid := "_UID=" + strconv.Itoa(os.Getuid())
		return []string{"_SYSTEMD_USER_UNIT=" + base + ".service", uid, "+", "USER_UNIT=" + base + ".service", uid, "+", "SYSLOG_IDENTIFIER=" + base, uid}
	}
	return []string{"_SYSTEMD_UNIT=" + base + ".service", "_UID=0", "+", "UNIT=" + base + ".service", "_PID=1", "+", "SYSLOG_IDENTIFIER=" + base, "_UID=0"}
}

// jobJournalArgs accepts JobJournalFixedArgs, then JobJournalMatches of
// one hearth-job.
func jobJournalArgs(args []string) error {
	n := len(JobJournalFixedArgs)
	if len(args) <= n {
		return invalid("want more than %d arguments, got %d", n, len(args))
	}
	for i, want := range JobJournalFixedArgs {
		if err := Literal(want)(args[i]); err != nil {
			return err
		}
	}
	unit, user := strings.CutPrefix(args[n], "_SYSTEMD_USER_UNIT=")
	if !user {
		unit, _ = strings.CutPrefix(args[n], "_SYSTEMD_UNIT=")
	}
	base, ok := strings.CutSuffix(unit, ".service")
	if !ok || !jobBaseRe.MatchString(base) || !slices.Equal(args[n:], JobJournalMatches(base, user)) {
		return invalid("not a scheduled job's journal matches")
	}
	return nil
}

// JournalFixedArgs start every journalctl-unit command line.
var JournalFixedArgs = []string{"--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE,PRIORITY,_PID,SYSLOG_IDENTIFIER"}

// JournalQueryFixedArgs start every journalctl-query command line.
var JournalQueryFixedArgs = []string{"--quiet", "--no-pager", "--output=json", "--reverse", "--case-sensitive=no",
	"--output-fields=MESSAGE,PRIORITY,_PID,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT,_SYSTEMD_USER_UNIT"}

// MaxCrashLines bounds what one crash or out-of-memory query returns.
const MaxCrashLines = 500

// coredumpMessageID is systemd-coredump's catalog ID.
const coredumpMessageID = "fc2e22bc6ee647b6b90729ab34a250b1"

var (
	crashFlags = []string{"--quiet", "--no-pager", "--output=json", "--reverse", "--lines=500",
		"--output-fields=COREDUMP_COMM,COREDUMP_EXE,COREDUMP_SIGNAL_NAME,COREDUMP_UNIT,COREDUMP_USER_UNIT,COREDUMP_CGROUP"}
	oomFlags = []string{"--quiet", "--no-pager", "--output=json", "--reverse", "--lines=500",
		"--output-fields=MESSAGE", "--grep=^oom-kill:constraint="}
)

// systemd's catalog IDs for a sleep state entered and left.
const (
	SleepEnteredID = "6bbd95ee977941e497c48be27c254128"
	SleepLeftID    = "8811e6df2a8e40f58a94cea26f8ebf14"
)

var sleepFlags = []string{"--quiet", "--no-pager", "--output=json", "--reverse", "--lines=500", "--output-fields=MESSAGE_ID,SLEEP"}

// SleepArgs is journalctl-sleep's command line from a unix time.
// CalendarPastIterations bounds the elapses one calendar-past lists.
const CalendarPastIterations = 1000

var baseTimeRe = lazyre.New(`^--base-time=@[0-9]{1,12}$`)

// BaseTime accepts "--base-time=@<unix seconds>".
func BaseTime(s string) error {
	if !baseTimeRe.MatchString(s) {
		return invalid("want --base-time=@<unix seconds>, got %q", s)
	}
	return nil
}

// CalendarPastArgs are calendar-past's arguments for expr after base.
func CalendarPastArgs(base int64, expr string) []string {
	return []string{"calendar", "--base-time=@" + strconv.FormatInt(base, 10), "--iterations=" + strconv.Itoa(CalendarPastIterations), "--", expr}
}

func SleepArgs(since int64) []string {
	return slices.Concat(sleepFlags, []string{"--since=@" + strconv.FormatInt(since, 10), "MESSAGE_ID=" + SleepEnteredID, "MESSAGE_ID=" + SleepLeftID})
}

// MaxSSHLines bounds what one SSH login query returns.
const MaxSSHLines = 5000

var (
	sshFlags   = []string{"--quiet", "--no-pager", "--output=json", "--reverse", "--lines=5000", "--output-fields=MESSAGE"}
	sshMatches = []string{"_UID=0", "SYSLOG_IDENTIFIER=sshd", "SYSLOG_IDENTIFIER=sshd-session"}
)

// SSHArgs is journalctl-ssh's command line from a unix time.
func SSHArgs(since int64) []string {
	return slices.Concat(sshFlags, []string{"--since=@" + strconv.FormatInt(since, 10)}, sshMatches)
}

// CrashArgs is journalctl-crashes' command line from a unix time.
func CrashArgs(since int64) []string {
	return slices.Concat(crashFlags, []string{"--since=@" + strconv.FormatInt(since, 10), "MESSAGE_ID=" + coredumpMessageID})
}

// OOMArgs is journalctl-oom's command line from a unix time.
func OOMArgs(since int64) []string {
	return slices.Concat(oomFlags, []string{"--since=@" + strconv.FormatInt(since, 10), "_TRANSPORT=kernel"})
}

// journalFixed accepts flags, --since=@<unix>, then the matches, and nothing else.
func journalFixed(flags []string, matches ...string) func([]string) error {
	vs := make([]Validator, 0, len(flags)+1+len(matches))
	for _, f := range flags {
		vs = append(vs, Literal(f))
	}
	vs = append(vs, func(s string) error {
		v, ok := strings.CutPrefix(s, "--since=")
		if !ok || !journalTimeRe.MatchString(v) {
			return invalid("not a start time: %q", s)
		}
		return nil
	})
	for _, m := range matches {
		vs = append(vs, Literal(m))
	}
	return exactly(vs...)
}

// MaxJournalGrep bounds --grep= for journalctl-query.
const MaxJournalGrep = 512

var (
	journalTimeRe = lazyre.New(`^@[0-9]{1,12}$`)
	journalBootRe = lazyre.New(`^[0-9a-f]{32}$`)
)

// journalQueryArgs accepts JournalQueryFixedArgs, --lines=<n>, then each of
// these at most once, values always joined to their flag: --priority=<0-7>,
// --since=@<unix>, --until=@<unix>, --boot=<id>, --unit= or --user-unit=,
// --after-cursor=, --grep=<one line>.
func journalQueryArgs(args []string) error {
	n := len(JournalQueryFixedArgs)
	if len(args) <= n {
		return invalid("want more than %d arguments, got %d", n, len(args))
	}
	for i, want := range JournalQueryFixedArgs {
		if err := Literal(want)(args[i]); err != nil {
			return err
		}
	}
	lines, ok := strings.CutPrefix(args[n], "--lines=")
	if v, err := strconv.Atoi(lines); !ok || err != nil || v < 1 || v > MaxJournalLines || strconv.Itoa(v) != lines {
		return invalid("bad --lines argument %q", args[n])
	}
	seen := map[string]bool{}
	for _, a := range args[n+1:] {
		flag, value, ok := strings.Cut(a, "=")
		if !ok || seen[flag] {
			return invalid("bad or repeated argument %q", a)
		}
		seen[flag] = true
		var err error
		switch flag {
		case "--priority":
			err = OneOf("0", "1", "2", "3", "4", "5", "6", "7")(value)
		case "--since", "--until":
			if !journalTimeRe.MatchString(value) {
				err = invalid("bad time %q", value)
			}
		case "--boot":
			if !journalBootRe.MatchString(value) {
				err = invalid("bad boot %q", value)
			}
		case "--unit", "--user-unit":
			err = UnitName(value)
		case "--after-cursor":
			if !journalCursorRe.MatchString(value) {
				err = invalid("bad cursor")
			}
		case "--grep":
			err = journalGrep(value)
		default:
			err = invalid("unexpected argument %q", a)
		}
		if err != nil {
			return err
		}
	}
	if seen["--unit"] && seen["--user-unit"] {
		return invalid("one unit at a time")
	}
	if seen["--since"] && seen["--after-cursor"] {
		return invalid("journalctl refuses --since with a cursor")
	}
	return nil
}

func journalGrep(s string) error {
	if s == "" || len(s) > MaxJournalGrep || !utf8.ValidString(s) {
		return invalid("bad search text")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return invalid("bad search text")
		}
	}
	return nil
}

// MaxJournalLines bounds --lines= for journalctl-unit.
const MaxJournalLines = 1000

var journalCursorRe = lazyre.New(`^[a-z]=[0-9a-f]{1,64}(;[a-z]=[0-9a-f]{1,64}){0,15}$`)

// journalArgs accepts JournalFixedArgs, then --lines=<1..MaxJournalLines>,
// then --unit=<unit> or --user-unit=<unit>, then optionally
// --after-cursor=<cursor>.
func journalArgs(args []string) error {
	n := len(JournalFixedArgs)
	if len(args) != n+2 && len(args) != n+3 {
		return invalid("want %d or %d arguments, got %d", n+2, n+3, len(args))
	}
	for i, want := range JournalFixedArgs {
		if err := Literal(want)(args[i]); err != nil {
			return err
		}
	}
	lines, ok := strings.CutPrefix(args[n], "--lines=")
	if v, err := strconv.Atoi(lines); !ok || err != nil || v < 1 || v > MaxJournalLines || strconv.Itoa(v) != lines {
		return invalid("bad --lines argument %q", args[n])
	}
	unit, ok := strings.CutPrefix(args[n+1], "--unit=")
	if !ok {
		unit, ok = strings.CutPrefix(args[n+1], "--user-unit=")
	}
	if !ok {
		return invalid("want --unit= or --user-unit=, got %q", args[n+1])
	}
	if err := UnitName(unit); err != nil {
		return err
	}
	if len(args) == n+3 {
		c, ok := strings.CutPrefix(args[n+2], "--after-cursor=")
		if !ok || !journalCursorRe.MatchString(c) {
			return invalid("bad --after-cursor argument")
		}
	}
	return nil
}

// gsettingsEnv is what gsettings needs to find the schemas and the session
// bus.
var gsettingsEnv = []string{"HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "XDG_CONFIG_HOME", "XDG_DATA_DIRS"}

// GSettingsKeys are the settings Hearth may read or write, "schema key", with
// the shape of their values as gsettings prints and parses them.
var GSettingsKeys = map[string]Validator{
	"org.gnome.desktop.background picture-uri":      GSettingsFileURI,
	"org.gnome.desktop.background picture-uri-dark": GSettingsFileURI,
	"org.gnome.desktop.notifications show-banners":  OneOf("true", "false"),
}

// gsettingsFileURIRe is a quoted file URI with no quote, backslash, space or
// control character inside, so it is one GVariant string and nothing else.
var gsettingsFileURIRe = lazyre.New(`^'file:///[A-Za-z0-9%/._~!$&()*+,;=:@-]+'$`)

// GSettingsFileURI checks a wallpaper value: a quoted, percent-encoded
// file:// URI.
func GSettingsFileURI(s string) error {
	if len(s) > 4096 || !gsettingsFileURIRe.MatchString(s) {
		return invalid("not a quoted file URI")
	}
	return nil
}

// gsettingsArgs accepts get <schema> <key>, or set <schema> <key> <value>
// with the value of that key's shape.
func gsettingsArgs(set bool) func([]string) error {
	return func(args []string) error {
		want, verb := 3, "get"
		if set {
			want, verb = 4, "set"
		}
		if len(args) != want || args[0] != verb {
			return invalid("want %s <schema> <key>%s", verb, map[bool]string{true: " <value>"}[set])
		}
		v, ok := GSettingsKeys[args[1]+" "+args[2]]
		if !ok {
			return invalid("setting %s %s is not allowed", args[1], args[2])
		}
		if set {
			return v(args[3])
		}
		return nil
	}
}

var micRecording = lazyre.New(`^/tmp/hearth-mic-[0-9]{1,12}/r\.wav$`)

// MicRecording accepts the microphone test's temporary file.
func MicRecording(s string) error {
	if !micRecording.MatchString(s) {
		return invalid("not a recording of the microphone test")
	}
	return nil
}

// exactly returns a Spec.Validate that requires one argument per validator,
// in order.
func exactly(vs ...Validator) func([]string) error {
	return func(args []string) error {
		if len(args) != len(vs) {
			return invalid("want %d arguments, got %d", len(vs), len(args))
		}
		for i, v := range vs {
			if err := v(args[i]); err != nil {
				return fmt.Errorf("argument %d: %w", i, err)
			}
		}
		return nil
	}
}

// VacuumArg accepts how much of the journal is kept: 100 to 4096 MB, or 7 to
// 3650 days.
func VacuumArg(s string) error {
	for prefix, r := range map[string]struct {
		unit     string
		min, max int
	}{"--vacuum-size=": {"M", 100, 4096}, "--vacuum-time=": {"d", 7, 3650}} {
		v, ok := strings.CutPrefix(s, prefix)
		if !ok {
			continue
		}
		v, ok = strings.CutSuffix(v, r.unit)
		if n, err := strconv.Atoi(v); ok && err == nil && n >= r.min && n <= r.max && strconv.Itoa(n) == v {
			return nil
		}
	}
	return invalid("not a journal size or age: %q", s)
}

// aptSimulatePrefix is the fixed start of every apt-get-simulate argv.
// No cache is written: hearthd's sandbox keeps /var read-only.
var aptSimulatePrefix = []string{"-s", "-q", "-o", "Debug::NoLocking=true", "-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache=", "autoremove"}

// MaxAptSimulate bounds the packages one simulation names.
const MaxAptSimulate = 64

// AptSimulateArgs accepts AptSimulate's argv: the fixed prefix, then up to
// MaxAptSimulate distinct package names.
func AptSimulateArgs(args []string) error {
	if len(args) < len(aptSimulatePrefix) || !slices.Equal(args[:len(aptSimulatePrefix)], aptSimulatePrefix) {
		return invalid("apt-get must be called as apt-get %s", strings.Join(aptSimulatePrefix, " "))
	}
	names := args[len(aptSimulatePrefix):]
	if len(names) > MaxAptSimulate {
		return invalid("at most %d packages", MaxAptSimulate)
	}
	seen := map[string]bool{}
	for _, n := range names {
		if err := DebPackageArch(n); err != nil {
			return err
		}
		if seen[n] {
			return invalid("%s is named twice", n)
		}
		seen[n] = true
	}
	return nil
}

// AptSimulate is the argv for simulating autoremove with names removed.
func AptSimulate(names ...string) []string {
	return append(slices.Clone(aptSimulatePrefix), names...)
}

// FixUnits are the units Tabib's fixes may start.
var FixUnits = []string{"hearth-fix-initramfs.service", "hearth-fix-hwdb.service", "hearth-fix-udev.service",
	"hearth-fix-sysfs.service", "hearth-fix-apt.service",
	"hearth-fix-grub.service", "hearth-fix-grub-once.service", "hearth-fix-grub-clear.service",
	"hearth-fix-sdboot.service", "hearth-fix-sdboot-once.service"}

// FixUnitStates asks what each of FixUnits is doing.
func FixUnitStates() []string { return append([]string{"show", "-P", "ActiveState"}, FixUnits...) }

// ConfigSnapshot starts the config history's snapshot, which hearth-fixd has
// taken before it writes to /etc (SECURITY S29).
var ConfigSnapshot = []string{"start", "hearth-config-snapshot.service"}

// FixUnitArgs accepts "start <one of FixUnits>", "daemon-reload",
// FixUnitStates and ConfigSnapshot.
func FixUnitArgs(args []string) error {
	if slices.Equal(args, ConfigSnapshot) || slices.Equal(args, FixUnitStates()) || len(args) == 1 && args[0] == "daemon-reload" || len(args) == 2 && args[0] == "start" && slices.Contains(FixUnits, args[1]) {
		return nil
	}
	return invalid("not a unit of a fix")
}

var aptPolicyPrefix = []string{"-q", "policy"}

// AptPolicy is apt-cache-policy's argv for one package, or for the sources
// when pkg is empty.
func AptPolicy(pkg string) []string {
	if pkg == "" {
		return slices.Clone(aptPolicyPrefix)
	}
	return append(slices.Clone(aptPolicyPrefix), pkg)
}

// AptPolicyArgs accepts what AptPolicy makes.
func AptPolicyArgs(args []string) error {
	if len(args) < 2 || len(args) > 3 || !slices.Equal(args[:2], aptPolicyPrefix) {
		return invalid("apt-cache must be called as apt-cache -q policy [name]")
	}
	if len(args) == 3 {
		return DebPackage(args[2])
	}
	return nil
}

var aptDryRunPrefix = []string{"-s", "-q", "-o", "Debug::NoLocking=true", "--no-install-recommends"}

// AptDryRun is apt-get-dry-run's argv: verb is install or remove.
func AptDryRun(verb string, pkgs []string) []string {
	return append(append(slices.Clone(aptDryRunPrefix), verb), pkgs...)
}

// AptDryRunArgs accepts what AptDryRun makes.
func AptDryRunArgs(args []string) error {
	n := len(aptDryRunPrefix)
	if len(args) < n+2 || len(args) > n+1+MaxAptSimulate || !slices.Equal(args[:n], aptDryRunPrefix) || args[n] != "install" && args[n] != "remove" {
		return invalid("not a dry run of install or remove")
	}
	for _, p := range args[n+1:] {
		if err := DebPackage(p); err != nil {
			return err
		}
		if strings.HasSuffix(p, "-") {
			return invalid("to apt-get install, a name ending in - means its removal")
		}
	}
	return nil
}

// aptMadisonPrefix is the fixed start of every apt-cache-madison argv.
var aptMadisonPrefix = []string{"-q", "-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache=", "madison"}

// AptMadisonArgs accepts AptMadison's argv: the fixed prefix, then 1 to
// MaxAptSimulate distinct package names without architecture.
func AptMadisonArgs(args []string) error {
	if len(args) <= len(aptMadisonPrefix) || !slices.Equal(args[:len(aptMadisonPrefix)], aptMadisonPrefix) {
		return invalid("apt-cache must be called as apt-cache %s <names>", strings.Join(aptMadisonPrefix, " "))
	}
	names := args[len(aptMadisonPrefix):]
	if len(names) > MaxAptSimulate {
		return invalid("at most %d packages", MaxAptSimulate)
	}
	seen := map[string]bool{}
	for _, n := range names {
		if err := DebPackage(n); err != nil {
			return err
		}
		if seen[n] {
			return invalid("%s is named twice", n)
		}
		seen[n] = true
	}
	return nil
}

// AptMadison is the argv listing the available versions of names.
func AptMadison(names ...string) []string {
	return append(slices.Clone(aptMadisonPrefix), names...)
}

var gitPrefix = []string{"--literal-pathspecs", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "log.showSignature=false", "-C"}

func gitArgs(dir string, args ...string) []string {
	return append(append(slices.Clone(gitPrefix), dir), args...)
}

// GitTracked lists the files git tracks at rel, a path below the repository.
func GitTracked(dir, rel string) []string {
	return gitArgs(dir, "ls-files", "-z", "--cached", "--", rel)
}

// GitCommit prints when the last commit was made.
func GitCommit(dir, _ string) []string {
	return gitArgs(dir, "rev-list", "--max-count=1", "--timestamp", "HEAD")
}

// GitStaged lists what is staged and not committed.
func GitStaged(dir, _ string) []string {
	return gitArgs(dir, "diff-index", "--cached", "--name-only", "-z", "HEAD")
}

// GitIndex lists the tracked files with their size and date as of the last
// look, for the caller to compare.
func GitIndex(dir, _ string) []string { return gitArgs(dir, "ls-files", "--cached", "--debug") }

// GitNew lists files that are neither tracked nor ignored.
func GitNew(dir, _ string) []string {
	return gitArgs(dir, "ls-files", "-z", "--others", "--exclude-standard", "--directory", "--no-empty-directory")
}

func gitSpec(shape func(dir, rel string) []string) Spec {
	return Spec{
		Paths: []string{"/usr/bin/git"},
		Validate: func(args []string) error {
			n := len(gitPrefix)
			if len(args) < n+2 {
				return invalid("git must be called with one of the fixed argument lists")
			}
			dir, rel := args[n], args[len(args)-1]
			if !slices.Equal(args, shape(dir, rel)) {
				return invalid("git must be called with one of the fixed argument lists")
			}
			if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
				return invalid("the repository must be a clean absolute path")
			}
			if filepath.IsAbs(rel) || filepath.Clean(rel) != rel || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
				return invalid("the path must be below the repository")
			}
			return nil
		},
		SetEnv: []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0",
			"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL="},
		Timeout:   30 * time.Second,
		MaxOutput: 16 << 20,
	}
}

var plainC = []string{"LANG=C", "LC_ALL=C", "LANGUAGE=C"}

// EtckeeperLog is git-etckeeper's command line.
var EtckeeperLog = []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "log.showSignature=false", "-c", "safe.directory=/etc",
	"-C", "/etc", "log", "--no-show-signature", "--no-color", "--max-count=500", "--format=%H%x09%ct%x09%s", "HEAD", "--"}

func literals(want []string) func([]string) error {
	vs := make([]Validator, len(want))
	for i, w := range want {
		vs[i] = Literal(w)
	}
	return exactly(vs...)
}

var (
	rootFlags   = []string{"--quiet", "--no-pager", "--output=json", "--lines=5000", "--output-fields=MESSAGE,_PID", "--grep=session (opened|closed) for user root"}
	rootMatches = []string{"_EXE=/usr/bin/sudo", "_EXE=/usr/bin/su", "_EXE=/usr/bin/pkexec", "_EXE=/usr/bin/login", "_EXE=/usr/sbin/sshd", "_EXE=/usr/lib/openssh/sshd-session"}
)

// RootArgs is journalctl-root's command line from a unix time.
func RootArgs(since int64) []string {
	return slices.Concat(rootFlags, []string{"--since=@" + strconv.FormatInt(since, 10)}, rootMatches)
}

var debFileRe = lazyre.New(`^/[^\x00-\x1f]*/[a-z0-9][a-z0-9+.-]*_[A-Za-z0-9.+~%-]+_[a-z0-9-]+\.deb$`)

func debFile(s string) error {
	if !debFileRe.MatchString(s) || path.Clean(s) != s {
		return invalid("not a package file: %q", s)
	}
	return nil
}

var unitFileRe = lazyre.New(`^(?:/etc|/run|/usr/local/lib|/usr/lib|/lib)/systemd/system/[A-Za-z0-9:_.@][A-Za-z0-9:_.@-]{0,200}\.(?:service|socket|timer|mount|automount|path|target|swap|slice)$`)

// unitFile accepts the full path of a system unit's file.
func unitFile(s string) error {
	if !unitFileRe.MatchString(s) {
		return invalid("not a unit file: %q", s)
	}
	return nil
}
