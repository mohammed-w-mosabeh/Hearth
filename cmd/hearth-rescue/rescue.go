package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/fullpoint"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
)

type rescue struct {
	in      *bufio.Scanner
	out     io.Writer
	alone   bool // in place of the system
	full    *fullpoint.Maker
	light   *points.Store
	planner *points.Planner
	config  *confhist.Store
	etc     string
	restart func() error
}

// item is a point of either kind.
type item struct {
	id    string
	time  int64
	full  bool
	text  string
	extra string
}

// plain keeps text readable on a console without fonts, and free of anything
// that would steer the terminal.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r >= ' ' && r < 0x7f {
			return r
		}
		return '?'
	}, s)
}

func (r *rescue) say(format string, a ...any) { _, _ = fmt.Fprintf(r.out, format+"\n", a...) }

func (r *rescue) ask(prompt string) (string, error) {
	_, _ = fmt.Fprint(r.out, "\n"+prompt+" ")
	if !r.in.Scan() {
		return "", cmp.Or(r.in.Err(), io.EOF)
	}
	return strings.TrimSpace(r.in.Text()), nil
}

// sure asks for a whole word, so that no stray key does anything.
func (r *rescue) sure(what string) bool {
	a, err := r.ask(what + "\nType YES in capital letters to go on, anything else to stop:")
	if err != nil || a != "YES" {
		r.say("Nothing was changed.")
		return false
	}
	return true
}

func stamp(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15:04") }

func size(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%d MB", (n+1<<20-1)>>20)
}

var triggers = map[string]string{points.ByUpdate: "before an update", points.ByHook: "before an update outside Hearth", points.ByHand: "made by hand", points.ByRollback: "before going back"}

func (r *rescue) items() []item {
	out := []item{}
	if l, err := r.full.Store.List(); err == nil {
		for _, p := range l {
			e := "whole system"
			if p.After != nil && !p.After.Health.OK {
				e += ", something stopped working after the update"
			} else if p.After != nil {
				e += ", all worked after the update"
			}
			out = append(out, item{id: p.ID, time: p.Time, full: true, text: triggers[p.Trigger], extra: e})
		}
	}
	if l, err := r.light.List(); err == nil {
		for _, p := range l {
			out = append(out, item{id: p.ID, time: p.Time, text: triggers[p.Trigger], extra: fmt.Sprintf("packages only, %d", len(p.Changes))})
		}
	}
	slices.SortStableFunc(out, func(a, b item) int { return cmp.Compare(b.time, a.time) })
	return out
}

func (r *rescue) list() []item {
	l := r.items()
	if len(l) == 0 {
		r.say("There are no restore points.")
		return l
	}
	r.say("\nRestore points, the newest first:\n")
	for i, p := range l {
		r.say("%4d  %s  %s (%s)", i+1, stamp(p.time), p.text, p.extra)
	}
	return l
}

func pick(l []item, name string) *item {
	n, err := strconv.Atoi(name)
	for i := range l {
		if err == nil && n == i+1 || l[i].id == name {
			return &l[i]
		}
	}
	return nil
}

func (r *rescue) run(ctx context.Context, args []string) error {
	point := func() (*item, error) {
		if len(args) != 2 {
			return nil, errors.New("say which restore point, by its number in the list")
		}
		if p := pick(r.items(), args[1]); p != nil {
			return p, nil
		}
		return nil, errors.New("there is no such restore point")
	}
	switch cmp.Or(append(args, "")[0], "menu") {
	case "menu":
		return r.menu(ctx)
	case "list":
		r.list()
		return nil
	case "show":
		p, err := point()
		if err != nil {
			return err
		}
		_, err = r.show(ctx, *p)
		return err
	case "restore":
		p, err := point()
		if err != nil {
			return err
		}
		return r.back(ctx, *p)
	case "finish":
		return r.finish(ctx)
	case "config":
		return r.undoConfig(ctx)
	case "kernel":
		return r.kernel()
	case "grub-entry": // for /etc/grub.d/42_hearth_rescue
		text, err := r.full.Machine.MenuEntry(r.full.Store)
		_, _ = io.WriteString(r.out, text)
		return err
	}
	return errors.New("use: hearth-rescue [list | show POINT | restore POINT | finish | config | kernel]")
}

func (r *rescue) menu(ctx context.Context) error {
	r.say("\n==============================================\n  HEARTH RESCUE\n  Nothing changes until you type YES.\n==============================================")
	for {
		cut := r.full.Store.Restoring()
		if cut != nil {
			r.say("\n!! Going back to a restore point was cut off. Choose 4 to finish it.")
		}
		r.say("\n  1  Go back to a restore point\n  2  Undo a change of settings files in /etc\n  3  Start the previous kernel once")
		if cut != nil {
			r.say("  4  Finish the restore that was cut off")
		}
		r.say("  5  Restart the machine")
		if !r.alone {
			r.say("  0  Leave")
		}
		a, err := r.ask("Type a number and press Enter:")
		if err != nil {
			return err
		}
		switch {
		case a == "1":
			l := r.list()
			if len(l) == 0 {
				continue
			}
			a, err := r.ask("Which one? Its number, or nothing to go back to the menu:")
			if err != nil {
				return err
			}
			if p := pick(l, a); p != nil {
				err = r.back(ctx, *p)
			} else if a != "" {
				err = errors.New("there is no such number")
			}
			r.trouble(err)
		case a == "2":
			r.trouble(r.undoConfig(ctx))
		case a == "3":
			r.trouble(r.kernel())
		case a == "4" && cut != nil:
			r.trouble(r.finish(ctx))
		case a == "5":
			if r.alone {
				return nil
			}
			if r.sure("The machine restarts at once.") {
				return r.restart()
			}
		case a == "0" && !r.alone:
			return nil
		}
	}
}

func (r *rescue) trouble(err error) {
	if err != nil {
		r.say("\nIt did not work: %s", plain(err.Error()))
	}
}

var blocked = map[string]string{
	fullpoint.NoTree:    "the copy is not there, or its disk cannot be opened",
	fullpoint.NoKernel:  "the machine would not start afterwards: the kernel of the boot menu is missing",
	fullpoint.NoModules: "the machine would not start properly afterwards: the kernel in /boot has no modules in this restore point",
	fullpoint.NoRoom:    "there is not enough free space",
	fullpoint.NoGood:    "the copy is damaged",
	fullpoint.NoOff:     "full restore points were never set up on this machine",
}

func (r *rescue) show(ctx context.Context, p item) (hash string, err error) {
	if !p.full {
		return r.showLight(ctx, p)
	}
	r.say("\nLooking at what would change. This can take some minutes.")
	v, err := r.full.Preview(ctx, p.id)
	if err != nil {
		return "", err
	}
	if v.Blocked != "" {
		return "", errors.New(blocked[v.Blocked] + " " + v.Detail)
	}
	r.say("\nGoing back to %s would:", stamp(p.time))
	r.say("  - write %d files (%s) and delete %d", v.Write, size(v.Bytes), v.Delete)
	r.say("  - change %d packages", len(v.Packages))
	for _, c := range v.Packages[:min(len(v.Packages), 12)] {
		r.say("      %s: %s -> %s", plain(c.Name), plain(cmp.Or(c.Now, "not there")), plain(cmp.Or(c.Then, "removed")))
	}
	if n := len(v.Packages) - 12; n > 0 {
		r.say("      and %d more", n)
	}
	r.say("  - change %d files in /etc", len(v.Config))
	for _, c := range v.Config[:min(len(v.Config), 12)] {
		r.say("      %s (%s)", plain(c.Path), c.Do)
	}
	if v.Accounts {
		r.say("  - bring back the users and passwords of that day")
	}
	r.say("  - start with the kernel %s", plain(v.Kernel))
	r.say("Your own files in /home and what containers and databases hold are not touched.")
	return v.Hash, nil
}

func (r *rescue) back(ctx context.Context, p item) error {
	hash, err := r.show(ctx, p)
	if err != nil {
		return err
	}
	if !r.sure("") {
		return nil
	}
	if !p.full {
		return r.backLight(ctx, p, hash)
	}
	return r.restore(ctx, p.id, hash)
}

func (r *rescue) restore(ctx context.Context, id, hash string) error {
	r.say("\nGoing back. Do not switch the machine off. If it is cut off all the same,\nstart hearth-rescue again and finish it.")
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
				if w := r.full.Store.Work(); w != nil && w.Total > 0 {
					r.say("  %s of %s", size(w.Done), size(w.Total))
				}
			}
		}
	}()
	out, err := r.full.Restore(ctx, id, hash)
	stop()
	if err != nil {
		return err
	}
	if !out.Done {
		return errors.New(cmp.Or(blocked[out.Error], out.Error) + " " + out.Detail)
	}
	r.say("\nDone: %d files. The machine has to restart now.", out.Files)
	for _, f := range out.Failed {
		r.say("  not brought back: /%s", plain(f))
	}
	if r.alone {
		if _, err := r.ask("Press Enter to go back to the menu, then choose 5 to restart."); err != nil {
			return err
		}
		return nil
	}
	if r.sure("Restart the machine now?") {
		return r.restart()
	}
	return nil
}

func (r *rescue) finish(ctx context.Context) error {
	c := r.full.Store.Restoring()
	if c == nil {
		return errors.New("no restore was cut off")
	}
	r.say("\nThe restore to %s began on %s and was cut off.\nThe system is a mixture until it is finished.", c.Point, stamp(c.Began))
	if !r.sure("") {
		return nil
	}
	return r.restore(ctx, c.Point, "")
}

func (r *rescue) showLight(ctx context.Context, p item) (string, error) {
	if r.alone {
		return "", errors.New("this one holds only packages, and apt cannot run here. Choose one that says \"whole system\", or restart into recovery mode and run hearth-rescue there")
	}
	done, err := r.light.Lock()
	if err != nil {
		return "", err
	}
	v, err := r.planner.Plan(ctx, p.id, nil)
	done()
	if err != nil {
		return "", err
	}
	r.say("\nGoing back to %s would:", stamp(p.time))
	for _, i := range v.Back {
		r.say("  - bring back %s %s (now %s)", plain(i.Name), plain(i.Then), plain(cmp.Or(i.Now, "not there")))
	}
	for _, i := range v.Remove {
		r.say("  - remove %s", plain(i.Name))
	}
	for _, i := range v.Stay {
		r.say("  - leave %s as it is", plain(i.Name))
	}
	if len(v.Blocked) > 0 {
		return "", errors.New("apt refuses: " + strings.Join(v.Blocked, " "))
	}
	if len(v.Back)+len(v.Remove) == 0 {
		return "", errors.New("nothing would change")
	}
	return v.Hash, nil
}

func (r *rescue) backLight(ctx context.Context, p item, hash string) error {
	r.say("\nGoing back. This can take some minutes.")
	out, err := r.planner.Rollback(ctx, points.RollbackRequest{Point: p.id, Include: []string{}, Hash: hash})
	if err != nil {
		return err
	}
	if !out.Done {
		return errors.New(strings.Join(append([]string{out.Error}, out.Lines...), "\n"))
	}
	r.say("\nDone.")
	return nil
}

var left = map[string]string{
	confhist.NoProtected: "accounts and the identity of the machine are never undone",
	confhist.NoContent:   "its content was never kept, as it may hold a secret",
	confhist.NoFolder:    "the folder it was in is gone",
	confhist.NoType:      "a folder is where a file was, or the reverse",
	confhist.NoOther:     "it is not a file, a folder or a link",
	confhist.NoEmpty:     "the folder holds other files",
	confhist.NoSame:      "it already is as it was",
}

func (r *rescue) undoConfig(ctx context.Context) error {
	take := &confhist.Taker{Store: r.config, Etc: r.etc} // so that the undo is made against what is there now
	if _, err := take.Take(ctx); err != nil {
		return err
	}
	ids, err := r.config.IDs()
	if err != nil {
		return err
	}
	list := []*confhist.Snapshot{}
	for _, id := range slices.Backward(ids) {
		if s, err := r.config.Snapshot(id); err == nil && len(s.Changes) > 0 {
			if list = append(list, s); len(list) == 15 {
				break
			}
		}
	}
	if len(list) == 0 {
		r.say("No change of a settings file is known.")
		return nil
	}
	r.say("\nChanges in /etc, the newest first:\n")
	for i, s := range list {
		names := []string{}
		for _, c := range s.Changes[:min(len(s.Changes), 4)] {
			names = append(names, plain(c.At().Path))
		}
		more := ""
		if len(s.Changes) > 4 {
			more = fmt.Sprintf(" and %d more", len(s.Changes)-4)
		}
		r.say("%4d  %s  %s%s", i+1, stamp(s.Time), strings.Join(names, ", "), more)
	}
	a, err := r.ask("Which one is to be undone? Its number, or nothing to stop:")
	if err != nil || a == "" {
		return err
	}
	n, err := strconv.Atoi(a)
	if err != nil || n < 1 || n > len(list) {
		return errors.New("there is no such number")
	}
	s := list[n-1]
	entries := []string{}
	for _, c := range s.Changes[:min(len(s.Changes), 500)] {
		entries = append(entries, c.At().ID)
	}
	plan, err := r.config.PlanUndo(confhist.Request{Snapshot: s.ID, Entries: entries, Side: "old"})
	if err != nil {
		return err
	}
	for _, st := range plan.Steps {
		r.say("  - %s /etc/%s", st.Op, strings.TrimPrefix(plain(st.Path), "/etc/"))
	}
	for _, l := range plan.Left {
		r.say("  - leave %s as it is (%s)", plain(l.Path), cmp.Or(left[l.Reason], l.Reason))
	}
	if len(plan.Steps) == 0 {
		return errors.New("there is nothing to undo")
	}
	if !r.sure("The files get the content they had before that change. No program checks them here.") {
		return nil
	}
	out, err := r.config.UndoNow(ctx, r.etc, plan)
	if err != nil {
		return err
	}
	for _, f := range out.Failed {
		r.say("  failed: %s: %s", plain(f.Path), plain(f.Text))
	}
	r.say("\nDone: %d files.", len(out.Done))
	_, err = take.Take(ctx)
	return err
}

func (r *rescue) kernel() error {
	release, entry := r.full.Machine.PreviousKernel()
	if release == "" {
		return errors.New("it cannot be chosen here. Restart, open \"Advanced options\" in the boot menu and choose an older kernel there")
	}
	if !r.sure(fmt.Sprintf("The next start uses the kernel %s, once. The one after that is as usual.", plain(release))) {
		return nil
	}
	if err := r.full.Machine.StartOnce(entry); err != nil {
		return err
	}
	r.say("Chosen. Restart the machine to use it.")
	return nil
}
