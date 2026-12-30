package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd/fix"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// printable keeps a recipe's text from driving the terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f && r < 0xa0 {
			return '?'
		}
		return r
	}, s)
}

func show(w io.Writer, f proto.Fix) {
	_, _ = fmt.Fprintf(w, "%4d  %-9s  %s  %s\n", f.ID, f.State, f.CreatedAt, printable(f.Title))
	if f.Error != "" {
		_, _ = fmt.Fprintf(w, "      %s\n", printable(f.Error))
	}
}

// fixes is status, revert and revert-all.
func fixes(ctx context.Context, e *fix.Engine, log *audit.Writer, args []string, stdout, stderr io.Writer) int {
	usageError := func() int { _, _ = io.WriteString(stderr, usage); return 2 }
	record := func(cmd string, args any, err error) {
		en := audit.Entry{Helper: proto.Fixd, PeerUID: uint32(os.Getuid()), PeerPID: int32(os.Getpid()), Cmd: cmd, OK: err == nil} // #nosec G115 -- ids are not negative, and a pid fits
		if err != nil {
			en.ErrorCode = proto.CodeInternal
			var pe *proto.Error
			if errors.As(err, &pe) {
				en.ErrorCode = pe.Code
			}
		}
		en.Args, _ = json.Marshal(args)
		if aerr := log.Record(en); aerr != nil {
			// A read-only rescue system must not stop an undo.
			_, _ = fmt.Fprintf(stderr, "hearth-tabib: not in the audit log: %v\n", aerr)
		}
	}
	fail := func(err error) int {
		_, _ = fmt.Fprintf(stderr, "hearth-tabib: %v\n", err)
		return 1
	}
	var done []proto.Fix
	switch {
	case args[0] == "status" && len(args) == 1:
		list, err := e.Fixes(ctx)
		if err != nil {
			return fail(err)
		}
		if len(list.Fixes) == 0 {
			_, _ = fmt.Fprintln(stdout, "No fixes.")
		}
		for _, f := range list.Fixes {
			show(stdout, f)
		}
		return 0
	case args[0] == "revert" && len(args) == 2:
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil || id < 1 {
			return usageError()
		}
		res, err := e.Revert(ctx, id)
		record("Revert", proto.RevertArgs{ID: id}, err)
		if err != nil {
			return fail(err)
		}
		done = []proto.Fix{res.Fix}
	case args[0] == "revert-all" && len(args) == 1:
		var err error
		done, err = e.RevertAll(ctx)
		record("RevertAll", struct{}{}, err)
		if err != nil {
			return fail(err)
		}
		if len(done) == 0 {
			_, _ = fmt.Fprintln(stdout, "Nothing to undo.")
		}
	default:
		return usageError()
	}
	code, reboot := 0, false
	for _, f := range done {
		show(stdout, f)
		if f.State != proto.FixReverted {
			code = 1
		}
		reboot = reboot || f.Takes == proto.TakesReboot
	}
	if reboot {
		_, _ = fmt.Fprintln(stdout, "Restart the machine to finish.")
	}
	return code
}
