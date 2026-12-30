// Command hearth-helperctl sends one typed command to a Hissa or Tabib
// helper and prints the validated reply (a development tool;
// docs/specs/hissa-tabib.md, section 6):
//
//	hearth-helperctl netd Ping
//	hearth-helperctl fixd Ping
//	hearth-helperctl -socket /tmp/netd.sock netd Ping '{}'
//
// It has no privilege of its own: the socket's group decides who may call.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/client"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hearth-helperctl", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socket := fs.String("socket", "", "socket to use instead of the helper's standard one")
	timeout := fs.Duration("timeout", 10*time.Second, "time allowed for the call")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: hearth-helperctl [-socket path] [-timeout d] netd|fixd <Command> [args-json]")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 2 || fs.NArg() > 3 {
		fs.Usage()
		return 2
	}
	helper, cmd := fs.Arg(0), fs.Arg(1)
	if proto.SocketFor(helper) == "" {
		_, _ = fmt.Fprintf(stderr, "hearth-helperctl: unknown helper %q (netd or fixd)\n", helper)
		return 2
	}
	var cmdArgs any
	if fs.NArg() == 3 {
		if !json.Valid([]byte(fs.Arg(2))) {
			_, _ = fmt.Fprintln(stderr, "hearth-helperctl: args are not JSON")
			return 2
		}
		cmdArgs = json.RawMessage(fs.Arg(2))
	}
	c := client.New(helper)
	if *socket != "" {
		c.Path = *socket
	}
	c.Timeout = *timeout
	res, err := c.Raw(context.Background(), cmd, cmdArgs)
	if err != nil {
		var pe *proto.Error
		if errors.As(err, &pe) {
			_, _ = fmt.Fprintf(stderr, "hearth-helperctl: %s: %s\n", pe.Code, pe.Message)
		} else {
			_, _ = fmt.Fprintf(stderr, "hearth-helperctl: %v\n", err)
		}
		return 1
	}
	_, _ = fmt.Fprintln(stdout, string(res))
	return 0
}
