// Package grubcfg reads GRUB's menu and its environment block, for the fixes
// that try a boot setting once (Tabib) and for hearth-rescue.
package grubcfg

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Entry is one entry of grub.cfg.
type Entry struct {
	ID      string // with its submenus: "a>b"
	Top     bool
	Body    []string
	Kernel  string // the release in the linux line's path
	Options string // the linux line
}

var (
	menuRE   = lazyre.New(`^\s*(menuentry|submenu)\s.*\{\s*$`)
	menuIDRE = lazyre.New(`(?:\$menuentry_id_option|--id)\s+'?([^'\s]+)'?`)
	linuxRE  = lazyre.New(`^\s*linux(?:16|efi)?\s+\S*?/?vmlinu[zx]-(\S+)`)
	// idRE is an entry's name that is safe to choose.
	idRE = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._+:>-]{0,299}$`)
)

// Forgets is GRUB's own code that forgets the one-time choice.
const Forgets = "set next_entry=\n"

// Entries lists the menu.
func Entries(cfg string) []Entry {
	var out []Entry
	var subs []string
	var cur *Entry
	for l := range strings.Lines(cfg) {
		l = strings.TrimRight(l, "\n")
		t := strings.TrimSpace(l)
		switch {
		case cur != nil && t == "}":
			out = append(out, *cur)
			cur = nil
		case cur != nil:
			cur.Body = append(cur.Body, l)
			if m := linuxRE.FindStringSubmatch(l); m != nil {
				cur.Kernel, cur.Options = m[1], l
			}
		case menuRE.MatchString(l):
			id := ""
			if m := menuIDRE.FindStringSubmatch(l); m != nil {
				id = m[1]
			}
			if strings.HasPrefix(t, "submenu") {
				subs = append(subs, id)
				continue
			}
			cur = &Entry{ID: strings.Join(append(slices.Clone(subs), id), ">"), Top: len(subs) == 0}
		case t == "}" && len(subs) > 0:
			subs = subs[:len(subs)-1]
		}
	}
	return out
}

// Recovery reports whether it starts recovery mode.
func (e Entry) Recovery() bool {
	return strings.Contains(e.ID, "-recovery-") || slices.Contains(strings.Fields(e.Options), "recovery") || slices.Contains(strings.Fields(e.Options), "single")
}

// Default is the first entry that starts a kernel.
func Default(cfg string) *Entry {
	for _, e := range Entries(cfg) {
		if e.Kernel != "" && !e.Recovery() {
			return &e
		}
	}
	return nil
}

// ForKernel is the entry that starts a kernel release, "" for none. The top
// entry's name does not say which kernel it starts, so the one in the submenu
// goes first.
func ForKernel(cfg, release string, not ...string) string {
	id := ""
	for _, e := range Entries(cfg) {
		if e.Kernel == release && !e.Recovery() && !slices.Contains(not, e.ID) && idRE.MatchString(e.ID) && (id == "" || !e.Top) {
			id = e.ID
		}
	}
	return id
}

const (
	envSize = 1024
	envHead = "# GRUB Environment Block\n"
)

func setEnv(b []byte, key, value string) ([]byte, error) {
	if len(b) != envSize || !bytes.HasPrefix(b, []byte(envHead)) {
		return nil, errors.New("GRUB's environment block is not as expected")
	}
	out := []byte(envHead)
	for l := range strings.Lines(string(b[len(envHead):])) {
		if !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, key+"=") && strings.HasSuffix(l, "\n") {
			out = append(out, l...)
		}
	}
	out = append(out, key+"="+value+"\n"...)
	if len(out) > envSize {
		return nil, errors.New("GRUB's environment block is full")
	}
	return append(out, bytes.Repeat([]byte("#"), envSize-len(out))...), nil
}

// ChooseOnce writes the entry for the next start into the environment block,
// in place, because GRUB clears it by the block's place on the disk.
func ChooseOnce(env, entry string) error {
	if !idRE.MatchString(entry) {
		return errors.New("bad menu entry")
	}
	f, err := os.OpenFile(env, os.O_RDWR|unix.O_NOFOLLOW, 0) // #nosec G304 -- GRUB's own file
	if err != nil {
		return err
	}
	b := make([]byte, envSize+1)
	n, _ := f.ReadAt(b, 0)
	b, err = setEnv(b[:n], "next_entry", entry)
	if err == nil {
		_, err = f.WriteAt(b, 0)
	}
	return errors.Join(err, f.Sync(), f.Close())
}
