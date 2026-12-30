package confhist

import (
	"path"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/secret"
)

// never are paths whose content is not kept, whatever their mode: accounts,
// keys and passwords of networks, VPNs, mail and package sources.
var never = lazyre.New(`(?i)^(?:` + strings.Join([]string{
	`g?shadow[-~.].*|g?shadow`, `security/opasswd.*`, `\.pwd\.lock`,
	`ssh/ssh_host_.*key(?:\..*)?`, `(?:.*/)?id_(?:rsa|dsa|ecdsa|ed25519)[^/]*`, `ssl/private/.*`, `letsencrypt/(?:archive|live|accounts)/.*`,
	`NetworkManager/system-connections/.*`, `netplan/.*`, `systemd/network/.*\.netdev`, `wpa_supplicant/.*`, `iwd/.*`, `network/interfaces(?:\.d/.*)?`,
	`wireguard/.*`, `openvpn/.*`, `ipsec\.secrets.*`, `ipsec\.d/.*`, `swanctl/.*`, `strongswan.*/.*`, `ppp/(?:pap|chap)-secrets.*`, `ppp/peers/.*`, `openconnect/.*`, `tinc/.*`,
	`apt/auth\.conf(?:\.d/.*)?`, `(?:.*/)?krb5\.keytab.*`, `(?:.*/)?[^/]*\.(?:key|p12|pfx|jks|keytab|kdbx|gpg-key)`,
	`(?:.*/)?(?:\.?netrc|\.?pgpass|\.htpasswd|htpasswd|\.?smbcredentials|msmtprc|sasl_passwd[^/]*|dkimkeys/.*)`,
	`samba/(?:.*\.tdb|smbpasswd|private/.*)`, `docker/key\.json`, `chrony/chrony\.keys`, `ntp\.keys`, `bind/rndc\.key`, `credstore(?:\.encrypted)?/.*`, `cryptsetup-keys\.d/.*`, `luks/.*`,
	`mysql/debian\.cnf`, `cups/(?:printers|subscriptions)\.conf.*|cups/ssl/.*`, `X11/xrdp/.*`, `hearth/.*`,
}, "|") + `)$`)

// reviewed are files that not everyone may read, but which hold rules and
// not secrets.
var reviewed = lazyre.New(`^(?:sudoers|sudoers\.d/[^/]+|ufw/[^/]+\.(?:rules|init)|polkit-1/(?:rules\.d|localauthority\.conf\.d)/[^/]+|at\.(?:allow|deny)|cron\.(?:allow|deny)|crontab|cron\.d/[^/]+|cups/(?:cupsd|cups-files)\.conf|nftables\.conf|iptables/rules\.v[46]|audit/(?:auditd\.conf|audit\.rules|rules\.d/[^/]+)|libvirt/(?:qemu|libvirtd|network)\.conf)$`)

// withheld says why the content of a file is not kept, before it is read.
func withheld(e *Entry) string {
	if never.MatchString(e.Path) {
		return WhyName
	}
	// An ACL shows in the group bits, so a file opened to one more user is
	// still not open to everyone.
	if e.Mode&0o004 == 0 && !reviewed.MatchString(e.Path) {
		return WhyPrivate
	}
	if e.Size > maxContent {
		return WhyLarge
	}
	return ""
}

// keyText finds private keys and tokens by their own look.
var keyText = lazyre.New(strings.Join([]string{
	`-----BEGIN [A-Z0-9 ]*PRIVATE KEY`, `PuTTY-User-Key-File`, `AGE-SECRET-KEY-1`,
	`\bgh[opsur]_[A-Za-z0-9]{30,}`, `\bgithub_pat_[A-Za-z0-9_]{30,}`, `\bglpat-[A-Za-z0-9_-]{20,}`, `\bxox[abprs]-[A-Za-z0-9-]{10,}`,
	`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`, `\bAIza[A-Za-z0-9_-]{30,}`, `\bsk-[A-Za-z0-9_-]{20,}`, `\bsk_live_[A-Za-z0-9]{16,}`, `\btskey-[A-Za-z0-9-]{10,}`,
	`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.`, `\$(?:1|2[aby]|5|6|7|y|gy|argon2id?)\$[^\s:]{8,}`,
}, "|"))

// assigned finds a password set in plain text: "psk=...", "password: ...",
// "wpa-psk ...", also behind a comment sign.
var assigned = lazyre.New(`(?im)^[^\n]*?(?:\b(?:wpa-)?(?:psk|passphrase|private-?key|preshared-?key)\s*[=: ]|(?:password|passwd|passphrase|secret|token|api_?key|access_?key|credentials?)["']?\s*=)\s*["']?([^\s"'#;,]{4,})`)

// plainValue are values that only look like a password being set.
var plainValue = lazyre.New(`(?i)^(?:yes|no|true|false|none|null|on|off|auto|optional|required|never|always|ask|prompt|system|files?|default|disabled|enabled|\$.*|%.*|<.*|/.*|\{.*|\d{1,5}|x+|\*+)$`)

// holdsSecret scans a content before it is kept.
func holdsSecret(b []byte) bool {
	if keyText.Match(b) {
		return true
	}
	for _, m := range assigned.FindAllSubmatch(b, 200) {
		if !plainValue.Match(m[1]) {
			return true
		}
	}
	return secretURL.Match(b)
}

// secretURL is an address with a user and a password in it.
var secretURL = lazyre.New(`(?i)\b[a-z][a-z0-9+.-]*://[^/\s:@#]+:[^/\s@#]+@`)

// harmless are words of system files that S19's list hits by chance. They are
// taken out before a line is judged, never from what is shown.
var harmless = lazyre.New(`(?i)\bNO?PASSWD:|\bPASSWD:|\bpasswd_\w+|/etc/(?:passwd|shadow|gshadow)\b|\bpam_\w+\.so\b|\b(?:nullok|use_authtok|try_first_pass|use_first_pass|authtok_type=)|\bauthorized_?keys\w*|\b(?:host|public|trusted)_?keys?\b|\bkeyring|\bkeyboard|\bkeymap|\bsecure_path\b|\bbypass|\bauthors?\b|\bsigned-by=\S+|/\S*key\S*\.(?:gpg|asc|pub)\b`)

// prose are words of comments and descriptions that name no secret, unless a
// value is set under them.
var prose = lazyre.New(`(?i)\b(?:keys|passwords|tokens|credentials|pass(?:es|ed|ing|ive|age)?|passes|authentication|authenticat(?:e|es|ed|or)|authori[sz](?:ation|ations|e|ed)|authority|authorities|authoring|authored|unauthori[sz]ed|NMTOKEN|public key(?: block)?|keywords?|common-(?:auth|password)|tokenizer|sysrq key|SSH_AUTH_SOCK|XAUTHORITY|etc/(?:passwd|shadow|gshadow))\b(\s*["']?\s*(?:[=:]|$))?|\$\{?PWD\b|\bHandle\w+Key\w*`)

func plainWords(s string) string {
	s = harmless.ReplaceAllString(s, " ")
	return prose.ReplaceAllStringFunc(s, func(w string) string {
		if strings.ContainsAny(w, "=:") {
			return w
		}
		return " "
	})
}

// pamLine starts a line of a PAM file or of nsswitch.conf.
var pamLine = lazyre.New(`^\s*-?(?:auth|account|password|session|passwd|shadow|gshadow|publickey)(?:\s|:)`)

// Masked replaces what a line of a file must not show.
const Masked = secret.Mask

// nameOnly is a single name, as it stands before "=" or ":".
var nameOnly = lazyre.New(`^\s*[#;]*\s*(?:export\s+|set\s+)?["']?[\w.-]{1,60}["']?\s*$`)

// maskLine makes a line fit to show: where it names a secret (S19), its value
// is replaced, and the second result says so.
func maskLine(path, s string) (string, bool) {
	t := cleanLine(s)
	judged := plainWords(t)
	if strings.HasPrefix(path, "pam.d/") || path == "nsswitch.conf" {
		judged = pamLine.ReplaceAllString(judged, " ")
	}
	if !secret.Line(judged) {
		return t, false
	}
	name, sep, value := t, "", ""
	if i := strings.IndexAny(t, "=:"); i > 0 {
		name, sep, value = t[:i], t[i:i+1], strings.TrimSpace(t[i+1:])
	} else if f := strings.Fields(t); len(f) == 2 {
		name, sep, value = f[0], " ", f[1]
	}
	if !nameOnly.MatchString(name) {
		return Masked, true
	}
	if value == "" || plainValue.MatchString(value) && !strings.HasPrefix(value, "$") && !strings.ContainsAny(value, " \t=:") {
		return t, false // "PasswordAuthentication no", or a name alone
	}
	return strings.TrimRight(name+sep, " ") + " " + Masked, true
}

func isControl(r rune) bool { return r != '\t' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0)) }

const maxLineRunes = 1000

// cleanLine keeps a line printable and bounded. Tabs stay.
func cleanLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if isControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
	if r := []rune(s); len(r) > maxLineRunes {
		s = string(r[:maxLineRunes])
	}
	return s
}

// refused are files that an undo never writes: accounts, whose files belong
// together, and the machine's identity.
var refused = []string{"passwd", "passwd-", "group", "group-", "shadow", "shadow-", "gshadow", "gshadow-", "subuid", "subuid-", "subgid", "subgid-", "machine-id"}

func isRefused(p string) bool { return slices.Contains(refused, path.Clean(p)) }
