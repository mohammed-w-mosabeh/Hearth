package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/homepage"
	"github.com/mohammed-w-mosabeh/hearth/internal/launcher"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// openService opens a saved service. hearthd names the address; this end
// checks it again before a program gets it.
func openService(ctx context.Context, c *client, o options, w io.Writer, open func(context.Context, string) error) error {
	body, err := c.get(ctx, "/api/v1/launcher/open?alias="+url.QueryEscape(o.alias))
	if errors.Is(err, errNotThere) {
		return fmt.Errorf("no service has the short name %q; the Launcher page shows them", o.alias)
	}
	if err != nil {
		return err
	}
	var s struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := json.Unmarshal(body, &s); err != nil {
		return fmt.Errorf("unexpected answer: %w", err)
	}
	if err := homepage.ValidLink(s.URL); err != nil {
		return err
	}
	if o.json {
		return raw(w, body)
	}
	if err := open(ctx, s.URL); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s: %s\n", clean(s.Name), clean(s.URL))
	return err
}

// openLink hands a link to the desktop, as hearthd open does.
func openLink(ctx context.Context, link string) error {
	return launcher.Open(ctx, launcher.Config{
		Session: func(ctx context.Context) (launcher.Bus, error) {
			c, err := dbusx.SessionBus(ctx)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		Start: func(name string, args ...string) error { return safeexec.Start(name, time.Second, args...) },
	}, link)
}
