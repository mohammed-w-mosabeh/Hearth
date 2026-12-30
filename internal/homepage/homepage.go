// Package homepage is the Launcher (docs/specs/plus.md C8): the saved
// addresses of self-hosted apps, the hosts they are on, whether they answer
// and, if not, why. It began as Home's tiles (SPEC 6), and its tables keep
// that name. Every connection it makes stays within SECURITY S21 and S27.
package homepage

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Topic carries the services' status: {"kind":"status","status":{"<id>":Status}}.
const Topic = "launcher"

// CardTopic carries the numbers: {"kind":"cards","cards":{"<id>":CardState}}.
// It is its own topic, so that only a page that shows them has them read.
const CardTopic = "launcher.cards"

// Limits on what is saved.
const (
	MaxServices  = 500
	MaxHosts     = 100
	maxMoreURLs  = 4
	maxAddresses = 5
	maxTags      = 10
)

// Store is the subset of store.DB the package needs.
type Store interface {
	Tiles(ctx context.Context) ([]store.Tile, error)
	CreateTile(ctx context.Context, t store.Tile) (int64, error)
	UpdateTile(ctx context.Context, t store.Tile) error
	SetTileCert(ctx context.Context, id int64, sha string) error
	DeleteTile(ctx context.Context, id int64) error
	SaveLayout(ctx context.Context, layout json.RawMessage, tiles []store.Tile) error
	CountOpen(ctx context.Context, id int64) error
	ClearOpens(ctx context.Context) error
	SetBackground(ctx context.Context, sha string, data []byte) error
	Background(ctx context.Context) (string, []byte, error)
	BackgroundSHA(ctx context.Context) (string, error)
	Setting(ctx context.Context, key string) (json.RawMessage, bool, error)
	Hosts(ctx context.Context) ([]store.Host, error)
	CreateHost(ctx context.Context, h store.Host) (int64, error)
	UpdateHost(ctx context.Context, h store.Host) error
	DeleteHost(ctx context.Context, id int64) error
	PutIcon(ctx context.Context, sha, mime string, data []byte) error
	Icon(ctx context.Context, sha string) (string, []byte, error)
	NewContainers(ctx context.Context, names []string) ([]string, error)
	SeeContainers(ctx context.Context, names []string) error
	DropOrphanIcons(ctx context.Context, age time.Duration) error
}

// Publisher is the subset of api.Hub the checker needs.
type Publisher interface {
	Publish(topic string, data any) error
	Subscribers(topic string) int
	Watch(topic string) <-chan struct{}
}

var (
	builtinRe = lazyre.New(`^builtin:[a-z0-9-]{1,32}$`)
	uploadRe  = lazyre.New(`^upload:[a-f0-9]{64}$`)
	shaRe     = lazyre.New(`^[a-f0-9]{64}$`)
)

func textOK(s string, minLen, maxLen int) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= minLen && n <= maxLen &&
		strings.IndexFunc(s, unicode.IsControl) < 0
}

// Validate checks a service from the form or from a file; it trims text.
func Validate(ctx context.Context, db Store, t *store.Tile) error {
	t.Name, t.Description, t.Group = strings.TrimSpace(t.Name), strings.TrimSpace(t.Description), strings.TrimSpace(t.Group)
	t.URL = strings.TrimSpace(t.URL)
	switch {
	case !textOK(t.Name, 1, 80):
		return errors.New("the name must be 1–80 characters")
	case !textOK(t.Description, 0, 200):
		return errors.New("the description must be at most 200 characters")
	case !textOK(t.Group, 0, 40):
		return errors.New("the group must be at most 40 characters")
	case t.Container != "" && !broker.ValidContainer(t.Container):
		return errors.New("not a container name")
	case t.Alias != "" && !ValidAlias(t.Alias):
		return errors.New("the short name may have a-z, 0-9 and dashes, at most 40")
	case t.Pin < 0 || t.Pin > 9:
		return errors.New("the digit must be 1–9")
	case t.CheckPort < 0 || t.CheckPort > 65535:
		return errors.New("the port to check must be 1–65535")
	case t.CheckTimeout < 0 || t.CheckTimeout > 30:
		return errors.New("the time limit must be 1–30 seconds")
	case t.CheckMethod != "" && t.CheckMethod != "GET" && t.CheckMethod != "HEAD":
		return errors.New("the method must be GET or HEAD")
	case len(t.MoreURLs) > maxMoreURLs:
		return errors.New("at most " + strconv.Itoa(maxMoreURLs) + " more addresses")
	case len(t.Tags) > maxTags:
		return errors.New("at most " + strconv.Itoa(maxTags) + " tags")
	case !validSize(t.Size):
		return errors.New("a tile is an icon, compact or a card")
	case t.ParentID < 0 || t.ParentID != 0 && t.ParentID == t.ID:
		return errors.New("a service cannot be its own helper")
	}
	for i, tag := range t.Tags {
		if t.Tags[i] = strings.TrimSpace(tag); !textOK(t.Tags[i], 1, 30) {
			return errors.New("a tag must be 1–30 characters")
		}
	}
	for _, u := range append([]string{t.URL}, t.MoreURLs...) {
		if err := ValidLink(u); err != nil {
			return err
		}
	}
	if _, err := parseCodes(t.CheckCodes); err != nil {
		return err
	}
	if t.CheckPath != "" {
		a, err := store.SplitAddress(t.URL)
		if err != nil {
			return err
		}
		a.Path = t.CheckPath
		if !strings.HasPrefix(t.CheckPath, "/") || len(t.CheckPath) > 1024 || ValidLink(a.String()) != nil {
			return errors.New("the path to check must start with /")
		}
	}
	card, err := ParseCard(t.Card)
	if err != nil {
		return err
	}
	if card != nil && card.App == cardContainer && t.Container == "" {
		return errors.New("choose the container whose numbers the tile shows")
	}
	if t.Card = json.RawMessage("null"); card != nil {
		if t.Card, err = json.Marshal(card); err != nil {
			return err
		}
	}
	switch {
	case t.Icon == "" || builtinRe.MatchString(t.Icon):
	case uploadRe.MatchString(t.Icon):
		if _, _, err := db.Icon(ctx, strings.TrimPrefix(t.Icon, "upload:")); err != nil {
			return errors.New("the uploaded icon is gone; upload it again")
		}
	default:
		return errors.New("not an icon")
	}
	return nil
}

// validParent checks that t's app exists and is not itself a helper, and
// that t has no helpers of its own.
func validParent(t store.Tile, tiles []store.Tile) error {
	if t.ParentID == 0 {
		return nil
	}
	i := slices.IndexFunc(tiles, func(x store.Tile) bool { return x.ID == t.ParentID })
	if i < 0 || tiles[i].ParentID != 0 {
		return errors.New("choose an app that is not itself a helper")
	}
	if t.ID != 0 && slices.ContainsFunc(tiles, func(x store.Tile) bool { return x.ParentID == t.ID }) {
		return errors.New("this app has helpers of its own")
	}
	return nil
}

// ValidateHost checks a host from the form or from a file.
func ValidateHost(h *store.Host) error {
	if h.Name = strings.TrimSpace(h.Name); !textOK(h.Name, 1, 60) {
		return errors.New("the name must be 1–60 characters")
	}
	if len(h.Addresses) < 1 || len(h.Addresses) > maxAddresses {
		return errors.New("a host has 1–" + strconv.Itoa(maxAddresses) + " addresses")
	}
	for i := range h.Addresses {
		h.Addresses[i] = strings.TrimSpace(h.Addresses[i])
		if err := ValidHost(h.Addresses[i]); err != nil {
			return err
		}
		if store.SelfHost(h.Addresses[i]) {
			return errors.New("that is this machine, which Hearth already knows")
		}
		if slices.Contains(h.Addresses[:i], h.Addresses[i]) {
			return errors.New("the same address twice")
		}
	}
	return nil
}
