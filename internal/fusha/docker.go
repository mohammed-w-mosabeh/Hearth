package fusha

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"syscall"

	"github.com/mohammed-w-mosabeh/hearth/internal/docker"
)

// Docker's findings (spec F9) come from the Docker module and go through it.
// Their IDs name the object: "docker.volume?id=…&named=1".
const (
	dockerIDs     = "docker."
	defaultDocker = "/var/lib/docker"
)

var dockerLabels = map[string]string{
	docker.SpaceContainer: "permanent", docker.SpaceBuild: "rebuild", docker.SpaceVolume: "permanent", docker.SpaceLog: "permanent",
}

// dockerErrand reads a Docker finding's ID.
func dockerErrand(base string, q url.Values) (errand, bool) {
	kind := strings.TrimPrefix(base, dockerIDs)
	e := errand{method: "docker", kind: kind, id: q.Get("id"), named: q.Get("named") == "1", app: q.Get("app")}
	e.days, _ = strconv.Atoi(q.Get("days"))
	e.fixed = e.app != "" || kind == docker.SpaceLog
	_, known := dockerLabels[kind]
	return e, (known || kind == docker.SpaceImage) && (e.id != "") == (kind != docker.SpaceBuild) && e.days >= 0
}

// dockers lists what Docker could let go of.
func (s *Service) dockers(ctx context.Context, set Settings) []Finding {
	if s.cfg.Broker == nil {
		return nil
	}
	items, err := docker.Space(ctx, s.cfg.Broker, set.DockerDays, s.cfg.Now())
	if err != nil {
		s.cfg.Log.Debug("fusha: Docker was not looked at", "err", err) // not installed, or not a member
		return nil
	}
	var st syscall.Stat_t
	if syscall.Lstat(s.cfg.Docker, &st) != nil && syscall.Lstat("/", &st) != nil {
		return nil
	}
	var out []Finding
	for _, it := range items {
		f := Finding{Category: "docker_" + it.Kind, Title: it.Name, Bytes: it.Bytes, Shared: min(it.Shared, it.Bytes), Label: dockerLabels[it.Kind],
			Confidence: "exact", InUseBy: it.UsedBy, Why: "docker_" + it.Kind, kind: "docker", dev: st.Dev}
		if !it.Last.IsZero() {
			f.LastActivity = stamp(it.Last.Unix())
		}
		kv := []string{"id", it.ID}
		switch it.Kind {
		case docker.SpaceImage:
			f.Label = "redownload"
			if it.Built {
				f.Label = "rebuild"
			}
			f.Preselect = it.Untagged
		case docker.SpaceBuild:
			f.Title, f.Preselect = "BuildKit", true
			kv = []string{"days", strconv.Itoa(set.DockerDays)}
		case docker.SpaceVolume:
			if it.Named {
				f.Why = "docker_named"
				kv = append(kv, "named", "1")
			}
		case docker.SpaceLog:
			if it.Capped {
				f.Why = "docker_capped"
			}
		}
		if it.App != "" {
			kv = append(kv, "app", it.App)
		}
		f.catalogID = junkID(dockerIDs+it.Kind, kv...)
		out = append(out, f)
	}
	return out
}
