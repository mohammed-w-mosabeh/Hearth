package flatperm

import (
	"errors"
	"slices"
)

var errCannot = errors.New("flatperm: this right cannot be set")

// wants are the modes that a kind can be switched to.
func wants(kind string) []string {
	switch kind {
	case KindShared, KindSockets, KindDevices, KindFeatures, KindPortal:
		return []string{ModeOff, ModeOn}
	case KindFiles:
		return []string{ModeOff, ModeRead, ModeWrite}
	case KindSession, KindSysbus:
		return []string{ModeOff, ModeSee, ModeTalk, ModeOwn}
	case KindDocument:
		return []string{ModeOff}
	}
	return nil
}

// edit changes the user's override for one app so that the right has the
// mode, and nothing else changes. below are the layers under it. What the
// layers below already say is not repeated.
func edit(below []layer, mine *keyfile, kind, key, mode string) (*keyfile, error) {
	if !slices.Contains(wants(kind), mode) {
		return nil, errCannot
	}
	is := func(k *keyfile) bool {
		got := ModeOff
		for _, r := range combine(append(slices.Clone(below), layer{FromMe, k})) {
			if r.Kind == kind && r.Key == key {
				got = r.Mode
			}
		}
		return got == mode || kind == KindFiles && mode == ModeWrite && got == ModeCreate
	}
	out := &keyfile{lines: slices.Clone(mine.lines)}
	switch kind {
	case KindSession, KindSysbus:
		group := groupSession
		if kind == KindSysbus {
			group = groupSystem
		}
		if !busNameRe.MatchString(key) {
			return nil, errCannot
		}
		out.set(group, key, "", true)
		if !is(out) {
			word := mode
			if mode == ModeOff {
				word = "none"
			}
			out.set(group, key, word, false)
		}
	case KindFiles:
		if f, ok := parseFS(escapePath(key)); !ok || f.key != key {
			return nil, errCannot
		}
		editList(out, KindFiles, func(it string) bool { f, ok := parseFS(it); return ok && f.key == key }, "")
		if !is(out) {
			item := escapePath(key)
			switch mode {
			case ModeOff:
				item = "!" + item
			case ModeRead:
				item += ":ro"
			}
			editList(out, KindFiles, nil, item)
		}
	default:
		if _, ok := known[kind][key]; !ok {
			return nil, errCannot
		}
		editList(out, kind, func(it string) bool { return it == key || it == "!"+key }, "")
		if !is(out) {
			item := key
			if mode == ModeOff {
				item = "!" + key
			}
			editList(out, kind, nil, item)
		}
	}
	// A folder's name with a zero byte or broken letters would make a file
	// that nobody reads any more.
	if _, err := parseKeyfile(out.bytes()); err != nil || !is(out) {
		return nil, errCannot
	}
	return out, nil
}

// editList drops items of a list in [Context], or adds one at its end.
func editList(k *keyfile, name string, drop func(item string) bool, add string) {
	v, _ := k.get(groupContext, name)
	var items []string
	for _, raw := range splitList(v) {
		if raw != "" && (drop == nil || !drop(unescape(raw))) {
			items = append(items, raw)
		}
	}
	if add != "" {
		items = append(items, escape(add))
	}
	k.set(groupContext, name, joinList(items), len(items) == 0)
}
