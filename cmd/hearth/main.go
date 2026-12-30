// Command hearth is the command line face of hearthd: read-only, through a
// read-only token (SECURITY S2a) on 127.0.0.1. Create the token on the Tokens
// page, named "cli" for the default file. `hearth mcp` is different: an AI
// client starts it, and it has a token of its own (SECURITY S36).
//
// Usage:
//
//	hearth [--json] [--token-file FILE] status|ports|alerts|units|containers|space
//	hearth [--json] space scan [--root DIR]
//	hearth [--json] open SHORT-NAME
//	hearth mcp [--client NAME]
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

const usage = `usage: hearth [--json] [--token-file FILE] <command>

commands:
  status       CPU, memory, disks and open alerts
  ports        listening sockets and who owns them
  alerts       recent alerts, newest first
  units        loaded systemd units
  containers   Docker containers
  restore      restore points, light and full
  backups      backups, their last runs and the last proven restore
  config       changed files in /etc, and what changed them
  updates      updates that wait, and why others do not arrive
  permissions  what Flatpak apps may do
  shares       shared folders (Samba)
  tailscale    the private network and what is open through it
  launcher     the services of the Launcher and their state
  ai           which AI clients may read Hearth
  space        how full the disks are, and what could go
  space scan   measure your home folder, or --root DIR in it, here and now;
               it only reads, and needs no token
  open NAME    open a service of the Launcher by its short name;
               with --json, only print its address
  mcp          for AI clients, which start it themselves: lets one read what
               Hearth shows. --client NAME says which one, as on the page
               AI clients, where it has to be switched on

--json prints what hearthd answered, for scripts.
The token is read from ~/.config/hearth/tokens/cli.token unless --token-file
says otherwise. Create it on Hearth's Tokens page, named "cli".
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run returns the exit code: 0 done, 1 failed, 2 bad usage.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	opts, err := parseArgs(args)
	if errors.Is(err, errHelp) {
		_, _ = io.WriteString(stdout, usage)
		return 0
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "hearth: %v\n\n%s", err, usage)
		return 2
	}
	if opts.scan {
		if err := spaceScan(ctx, opts.root, getenv("HOME"), opts.json, stdout); err != nil {
			_, _ = fmt.Fprintf(stderr, "hearth: %s\n", clean(err.Error()))
			return 1
		}
		return 0
	}
	if opts.command == "mcp" {
		if err := runMCP(ctx, opts.client, getenv, os.Stdin, stdout); err != nil {
			_, _ = fmt.Fprintf(stderr, "hearth: %s\n", clean(err.Error()))
			return 1
		}
		return 0
	}
	c, err := newClient(opts.tokenFile, getenv)
	if err == nil && opts.command == "open" {
		err = openService(ctx, c, opts, stdout, openLink)
	} else if err == nil {
		err = commands[opts.command](ctx, c, opts.json, stdout)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "hearth: %s\n", clean(err.Error()))
		return 1
	}
	return 0
}
