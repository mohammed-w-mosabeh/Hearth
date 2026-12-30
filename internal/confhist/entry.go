// Package confhist is the history of /etc (docs/specs/plus.md C1, SECURITY
// S29): a store in root's hands with one manifest per change, and what can be
// read from it. Its own units take the snapshots and write an undo; the
// broker only reads the store. Contents that may be secret never enter it.
package confhist

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Types of an entry.
const (
	TypeFile  = "f"
	TypeDir   = "d"
	TypeLink  = "l"
	TypeOther = "o" // sockets, pipes, devices
)

// Why the content of a file is not kept.
const (
	WhyName    = "name"    // on the list of files that hold secrets
	WhyPrivate = "private" // not everyone may read it, and it is on no list
	WhySecret  = "secret"  // a key or token was found in it
	WhyLarge   = "large"
	WhyRead    = "read" // it could not be read, or changed meanwhile
)

// Entry is one path as it was.
type Entry struct {
	ID    string            `json:"id"`
	Path  string            `json:"path"` // below /etc, without a slash in front
	Type  string            `json:"type"`
	Mode  uint32            `json:"mode"` // permission bits with setuid, setgid and sticky
	UID   uint32            `json:"uid"`
	GID   uint32            `json:"gid"`
	Size  int64             `json:"size,omitempty"`
	Mtime int64             `json:"mtime"` // ns
	Ctime int64             `json:"ctime"` // ns
	Ino   uint64            `json:"ino"`
	SHA   string            `json:"sha,omitempty"` // of the kept content
	MD5   string            `json:"md5,omitempty"` // of the same, as dpkg records it
	Link  string            `json:"link,omitempty"`
	Xattr map[string][]byte `json:"xattr,omitempty"` // ACLs among them
	Why   string            `json:"why,omitempty"`   // the content is not kept
}

// entryID names a path in requests. A path never comes from outside.
func entryID(path string) string {
	h := sha256.Sum256([]byte(path))
	return hex.EncodeToString(h[:8])
}

var entryIDRe = lazyre.New(`^[0-9a-f]{16}$`)

// ValidEntry reports whether s has the form of an entry ID.
func ValidEntry(s string) bool { return entryIDRe.MatchString(s) }

// oddPath: JSON cannot carry it unchanged, or nobody could read it.
func oddPath(p string) bool {
	return !utf8.ValidString(p) || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) || len(p) > 1024
}

// sameMeta compares mode, owner, ACLs and attributes.
func sameMeta(a, b *Entry) bool {
	return a.Mode == b.Mode && a.UID == b.UID && a.GID == b.GID && maps.EqualFunc(a.Xattr, b.Xattr, bytes.Equal)
}

// sameContent compares what a file holds. Where the content is not kept,
// only the time of the last write can tell: a hash of a short secret would
// give it away.
func sameContent(a, b *Entry) bool {
	switch {
	case a.Type != b.Type:
		return false
	case a.Type == TypeLink:
		return a.Link == b.Link
	case a.Type != TypeFile:
		return true
	case a.SHA != "" && b.SHA != "":
		return a.SHA == b.SHA
	case a.SHA == "" && b.SHA == "":
		return a.Mtime == b.Mtime && a.Size == b.Size
	}
	return false
}

// Kinds of a change.
const (
	KindAdded   = "added"
	KindRemoved = "removed"
	KindContent = "content"
	KindMeta    = "meta" // only mode, owner or attributes
)

// Change is one path that differs from the snapshot before.
type Change struct {
	Kind  string `json:"kind"`
	Old   *Entry `json:"old,omitempty"`
	New   *Entry `json:"new,omitempty"`
	When  int64  `json:"when,omitempty"` // Unix ms, as far as it can be known
	Cause Cause  `json:"cause"`
}

// At is the newer side, or the older of a removed path.
func (c *Change) At() *Entry {
	if c.New != nil {
		return c.New
	}
	return c.Old
}

// Causes.
const (
	CausePackage = "package"
	CauseHand    = "hand"
	CauseUnknown = "unknown"
	CauseHearth  = "hearth"
)

// Cause says who changed something, and how that is known.
type Cause struct {
	Kind string `json:"kind"`
	// Names are the packages with their versions, or Hearth's method.
	Names []string `json:"names,omitempty"`
	// Owner: the package owns the path. Without it the change only fell into
	// the time dpkg worked.
	Owner bool  `json:"owner,omitempty"`
	UID   int64 `json:"uid,omitempty"` // by hand: who had become root
}

// compare lists what changed from a to b.
func compare(a, b map[string]*Entry) []Change {
	var out []Change
	for id, n := range b {
		o := a[id]
		switch {
		case o == nil:
			out = append(out, Change{Kind: KindAdded, New: n})
		case !sameContent(o, n):
			out = append(out, Change{Kind: KindContent, Old: o, New: n})
		case !sameMeta(o, n):
			out = append(out, Change{Kind: KindMeta, Old: o, New: n})
		}
	}
	for id, o := range a {
		if b[id] == nil {
			out = append(out, Change{Kind: KindRemoved, Old: o})
		}
	}
	sortChanges(out)
	return out
}
