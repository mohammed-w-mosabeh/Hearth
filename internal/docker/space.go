package docker

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/stacks/spec"
)

// Disk space of Docker for the Disk space page (docs/specs/fusha.md F9):
// what could go, object by object, with what others share, and the removal
// of one.

// Kinds of SpaceItem.
const (
	SpaceImage     = "image"
	SpaceContainer = "container"
	SpaceBuild     = "build"
	SpaceVolume    = "volume"
	SpaceLog       = "log"
)

const composeProject = "com.docker.compose.project"

// SpaceItem is one thing that takes space and does not run.
type SpaceItem struct {
	Kind   string
	ID     string // full; empty for the build cache
	Name   string
	Bytes  int64
	Shared int64     // of Bytes, what other images hold too, or may
	Last   time.Time // last use known; zero if none is
	// Untagged: an image that lost its tags to a newer one.
	Untagged bool
	Built    bool   // an image made here, so no registry has it
	Named    bool   // a volume with a name of its own
	UsedBy   string // the stopped container that needs it
	App      string // the Hearth app it belongs to
	Capped   bool   // a log its container's settings bound
}

// maxAsked bounds how many images and containers are asked about one by one.
const maxAsked = 500

type usage struct {
	Images []struct {
		ID          string `json:"Id"`
		RepoTags    []string
		RepoDigests []string
		Labels      map[string]string
		Created     int64
		Size        int64
		SharedSize  int64
		Containers  int64
	}
	Containers []struct {
		ID      string `json:"Id"`
		Names   []string
		ImageID string
		State   string
		Created int64
		SizeRw  int64
		Labels  map[string]string
	}
	Volumes []struct {
		Name      string
		Labels    map[string]string
		CreatedAt string
		UsageData *struct{ RefCount, Size int64 }
	}
	BuildCache []struct {
		Type       string
		InUse      bool
		Shared     bool
		Size       int64
		CreatedAt  string
		LastUsedAt string
	}
}

// Space lists what takes space and was not used for days. Volumes are listed
// whatever their age, since Docker does not know it. What a stopped container
// needs, or an app owns, is listed as such.
func Space(ctx context.Context, b Broker, days int, now time.Time) ([]SpaceItem, error) {
	var u usage
	if err := b.Call(ctx, "docker.df", nil, &u); err != nil {
		return nil, err
	}
	before := now.AddDate(0, 0, -days)
	var apps []broker.StackInfo
	appsErr := b.Call(ctx, "stack.status", nil, &apps)
	// appOf names the app behind an object's labels. A Compose project counts
	// as one when the apps cannot be listed.
	appOf := func(labels map[string]string) string {
		if app := labels[spec.LabelStack]; app != "" {
			return app
		}
		p := labels[composeProject]
		if p != "" && (appsErr != nil || slices.ContainsFunc(apps, func(a broker.StackInfo) bool { return a.Name == p })) {
			return p
		}
		return ""
	}
	var out []SpaceItem
	users := map[string][]string{} // image → its containers
	running := map[string]bool{}   // images of containers that run
	name := map[string]string{}
	asked := 0
	for _, c := range u.Containers {
		n := short(c.ID)
		if len(c.Names) > 0 {
			n = strings.TrimPrefix(c.Names[0], "/")
		}
		name[c.ID] = n
		users[c.ImageID] = append(users[c.ImageID], n)
		if c.State != "exited" && c.State != "dead" && c.State != "created" {
			running[c.ImageID] = true
			continue
		}
		last := time.Unix(c.Created, 0)
		if c.State != "created" && asked < maxAsked {
			asked++
			var in struct {
				State struct{ FinishedAt time.Time }
			}
			if err := b.Call(ctx, "docker.containers.inspect", map[string]string{"id": c.ID}, &in); err != nil {
				continue // gone since, or its age is not known
			}
			if in.State.FinishedAt.After(last) {
				last = in.State.FinishedAt
			}
		}
		if last.Before(before) {
			out = append(out, SpaceItem{Kind: SpaceContainer, ID: c.ID, Name: n, Bytes: max(0, c.SizeRw), Last: last, App: appOf(c.Labels)})
		}
	}
	for _, i := range u.Images {
		if running[i.ID] || i.Containers > int64(len(users[i.ID])) {
			continue
		}
		it := SpaceItem{Kind: SpaceImage, ID: i.ID, Name: imageLabel(i.RepoTags, i.RepoDigests, i.ID), Bytes: i.Size, Shared: max(0, i.SharedSize), Last: time.Unix(i.Created, 0),
			Untagged: !slices.ContainsFunc(i.RepoTags, func(t string) bool { return t != "" && t != "<none>:<none>" }),
			Built:    len(i.RepoDigests) == 0 || i.Labels[composeProject] != ""}
		if by := users[i.ID]; len(by) > 0 {
			it.UsedBy = by[0]
		}
		if !it.Last.Before(before) {
			continue
		}
		// Created is when it was built, perhaps long before it was pulled.
		if asked < maxAsked {
			asked++
			var in struct {
				Metadata struct{ LastTagTime time.Time }
			}
			if err := b.Call(ctx, "docker.images.inspect", map[string]string{"id": i.ID}, &in); err != nil {
				continue
			}
			if in.Metadata.LastTagTime.After(it.Last) {
				it.Last = in.Metadata.LastTagTime
			}
		}
		if !it.Last.Before(before) {
			continue
		}
		if !it.Built {
			var made broker.ImageBuilt
			it.Built = b.Call(ctx, "docker.images.built", map[string]string{"id": i.ID}, &made) != nil || made.Built
		}
		out = append(out, it)
	}
	cache := SpaceItem{Kind: SpaceBuild}
	for _, r := range u.BuildCache {
		at := parsed(r.LastUsedAt)
		if at.IsZero() {
			at = parsed(r.CreatedAt)
		}
		if r.InUse || !at.Before(before) {
			continue
		}
		cache.Bytes += max(0, r.Size)
		if r.Shared { // an image may hold it as well, or not: Docker does not say
			cache.Shared += max(0, r.Size)
		}
		if at.After(cache.Last) {
			cache.Last = at
		}
	}
	if cache.Bytes > 0 {
		out = append(out, cache)
	}
	for _, v := range u.Volumes {
		if v.UsageData == nil || v.UsageData.RefCount != 0 || v.UsageData.Size < 0 {
			continue // used, or Docker does not know
		}
		it := SpaceItem{Kind: SpaceVolume, ID: v.Name, Name: v.Name, Bytes: v.UsageData.Size, Last: parsed(v.CreatedAt), Named: !broker.AnonymousVolume(v.Name, v.Labels), App: appOf(v.Labels)}
		if !it.Named {
			it.Name = short(v.Name)
		}
		out = append(out, it)
	}
	var logs []broker.ContainerLog
	if err := b.Call(ctx, "docker.logs.sizes", nil, &logs); err != nil {
		return nil, err
	}
	for _, l := range logs {
		if n := name[l.ID]; n != "" {
			it := SpaceItem{Kind: SpaceLog, ID: l.ID, Name: n, Bytes: l.Bytes, Capped: l.Limited}
			for _, c := range u.Containers {
				if c.ID == l.ID {
					it.App = appOf(c.Labels)
				}
			}
			out = append(out, it)
		}
	}
	return out, nil
}

// Reclaim removes one item of Space. The broker looks again and refuses what
// is in use by then.
func Reclaim(ctx context.Context, b Broker, kind, id string, days int, named bool) error {
	switch kind {
	case SpaceImage, SpaceContainer, SpaceVolume:
		return b.Call(ctx, "docker.space.remove", broker.SpaceRemoveParams{Kind: kind, ID: id, Named: named}, nil)
	case SpaceBuild:
		var pv broker.PrunePreview // for the broker's own clock
		if err := b.Call(ctx, "docker.prune.preview", map[string]string{"kind": "build"}, &pv); err != nil {
			return err
		}
		return b.Call(ctx, "docker.prune", map[string]any{"kind": "build", "until": pv.Until, "unused_days": days, "all": true}, nil)
	}
	return fmt.Errorf("docker: no way to remove a %s", kind)
}

func parsed(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Unix() <= 0 {
		return time.Time{}
	}
	return t
}

func short(id string) string { return shortHex(id) }

// imageLabel is an image's first tag, or where it came from, or its ID.
func imageLabel(tags, digests []string, id string) string {
	for _, t := range tags {
		if t != "" && t != "<none>:<none>" {
			return t
		}
	}
	for _, d := range digests {
		if repo, _, ok := strings.Cut(d, "@"); ok && repo != "" && repo != "<none>" {
			return repo + "@" + shortHex(id)
		}
	}
	return shortHex(id)
}
