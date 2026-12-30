package flatperm

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
)

// The permission store and the documents portal of the user's session.
const (
	storeDest = "org.freedesktop.impl.portal.PermissionStore"
	storePath = dbus.ObjectPath("/org/freedesktop/impl/portal/PermissionStore")
	docDest   = "org.freedesktop.portal.Documents"
	docPath   = dbus.ObjectPath("/org/freedesktop/portal/documents")
)

// Bus is what this package needs of the session bus.
type Bus interface {
	Call(ctx context.Context, dest string, path dbus.ObjectPath, method string, out []any, args ...any) error
	Close() error
}

// tables are the answers given in dialogs that Hearth can change.
var tables = []struct {
	key, table, id, group, on, off, breaks string
}{
	{"camera", "devices", "camera", GroupMedia, "yes", "no", "camera"},
	{"microphone", "devices", "microphone", GroupMedia, "yes", "no", "mic"},
	{"location", "location", "location", GroupSystem, "EXACT", "NONE", "location"},
	{"background", "background", "background", GroupSystem, "yes", "no", "background"},
	{"notifications", "notifications", "notification", GroupSystem, "yes", "no", "notify"},
}

// answers is what the store holds: right key, app, the words of the entry.
type answers map[string]map[string][]string

// document is a file that was given to an app in a file dialog.
type document struct {
	id, path string
	apps     map[string][]string
}

// has says whether somebody answers for name, or would when called.
func has(ctx context.Context, b Bus, name string) bool {
	var owned bool
	if err := b.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus.NameHasOwner", []any{&owned}, name); err == nil && owned {
		return true
	}
	var names []string
	err := b.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus.ListActivatableNames", []any{&names})
	return err == nil && slices.Contains(names, name)
}

func notFound(err error) bool {
	return dbusx.ErrorName(err) == "org.freedesktop.portal.Error.NotFound"
}

// portalWait bounds a look at one of the two. Where a portal cannot start, as
// the documents' one without fuse, the session bus says so only after two
// minutes, and it would do that for each call.
const portalWait = 5 * time.Second

// portalRest is how long a documents portal that did not answer is left alone.
const portalRest = 10 * time.Minute

// askStore reads the store; nil when there is none.
func askStore(ctx context.Context, b Bus) (answers, error) {
	ctx, cancel := context.WithTimeout(ctx, portalWait)
	defer cancel()
	if !has(ctx, b, storeDest) {
		return nil, nil
	}
	out := answers{}
	for _, t := range tables {
		var perms map[string][]string
		var data dbus.Variant
		if err := b.Call(ctx, storeDest, storePath, storeDest+".Lookup", []any{&perms, &data}, t.table, t.id); err != nil {
			if notFound(err) {
				continue
			}
			return nil, err
		}
		out[t.key] = perms
	}
	return out, nil
}

// maxDocs bounds how many files given to apps are looked at.
const maxDocs = 500

// askDocs reads the files that were given to apps. Documents that only
// belong to one app's own window are among them; the portal says which.
func askDocs(ctx context.Context, b Bus, apps []string) ([]document, error) {
	ctx, cancel := context.WithTimeout(ctx, portalWait)
	defer cancel()
	if !has(ctx, b, docDest) {
		return nil, nil
	}
	found := map[string]*document{}
	var out []document
	for _, app := range apps {
		var docs map[string][]byte
		if err := b.Call(ctx, docDest, docPath, docDest+".List", []any{&docs}, app); err != nil {
			return nil, err
		}
		for id, path := range docs {
			if found[id] != nil || len(found) >= maxDocs || !docID(id) {
				continue
			}
			var at []byte
			var perms map[string][]string
			if err := b.Call(ctx, docDest, docPath, docDest+".Info", []any{&at, &perms}, id); err != nil {
				at, perms = path, map[string][]string{app: {"read"}}
			}
			d := &document{id: id, path: strings.ToValidUTF8(string(bytes.TrimRight(at, "\x00")), "\uFFFD"), apps: perms}
			found[id] = d
			out = append(out, *d)
		}
	}
	slices.SortFunc(out, func(a, b document) int { return strings.Compare(a.path+a.id, b.path+b.id) })
	return out, nil
}

func docID(id string) bool {
	return id != "" && len(id) <= 64 && strings.Trim(id, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-_") == ""
}

// rights of one app out of both. Where nobody was asked yet there is
// nothing to show.
func portalRights(app string, a answers, docs []document) []Right {
	var out []Right
	for _, t := range tables {
		words, ok := a[t.key][app]
		if !ok || len(words) == 0 {
			continue
		}
		mode := ModeOn
		switch words[0] {
		case t.off, "no":
			mode = ModeOff
		case "ask":
			mode = ModeAsk
		}
		out = append(out, Right{ID: KindPortal + ":" + t.key, Kind: KindPortal, Key: t.key, Group: t.group, Mode: mode, From: FromDialog, Breaks: t.breaks})
	}
	for _, d := range docs {
		words := d.apps[app]
		if !slices.Contains(words, "read") {
			continue
		}
		mode := ModeRead
		if slices.Contains(words, "write") {
			mode = ModeWrite
		}
		out = append(out, Right{ID: KindDocument + ":" + d.id, Kind: KindDocument, Key: d.id, Group: GroupFiles, Mode: mode, From: FromDialog, Name: d.path, Breaks: "files"})
	}
	return out
}

// step is one thing that a change did, with what was there before.
type step struct {
	Kind   string   `json:"kind"` // file, portal or document
	Key    string   `json:"key,omitempty"`
	Path   string   `json:"path,omitempty"`   // of a document, to show
	Before *string  `json:"before,omitempty"` // a file's content; nil: there was none
	After  *string  `json:"after,omitempty"`
	Had    []string `json:"had,omitempty"` // the store's words; nil: no entry
	Has    []string `json:"has,omitempty"`
}

const (
	stepFile     = "file"
	stepPortal   = "portal"
	stepDocument = "document"
)

// put writes words into the store, or takes the entry out with nil.
func put(ctx context.Context, b Bus, app string, s step, words []string) error {
	if s.Kind == stepDocument {
		if words == nil {
			return b.Call(ctx, docDest, docPath, docDest+".RevokePermissions", nil, s.Key, app, s.Had)
		}
		return b.Call(ctx, docDest, docPath, docDest+".GrantPermissions", nil, s.Key, app, words)
	}
	i := slices.IndexFunc(tables, func(t struct{ key, table, id, group, on, off, breaks string }) bool { return t.key == s.Key })
	if i < 0 {
		return errCannot
	}
	t := tables[i]
	if words == nil {
		err := b.Call(ctx, storeDest, storePath, storeDest+".DeletePermission", nil, t.table, t.id, app)
		if notFound(err) {
			return nil
		}
		return err
	}
	return b.Call(ctx, storeDest, storePath, storeDest+".SetPermission", nil, t.table, true, t.id, app, words)
}

// words for a mode of a portal right.
func portalWords(key, mode string, now int64) []string {
	for _, t := range tables {
		if t.key != key {
			continue
		}
		w := t.off
		if mode == ModeOn {
			w = t.on
		}
		if t.table == "location" { // with the time of the last use
			return []string{w, strconv.FormatInt(now, 10)}
		}
		return []string{w}
	}
	return nil
}
