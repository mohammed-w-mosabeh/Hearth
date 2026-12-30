package broker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Disk space of Docker (SECURITY S16s): what a container's log takes, which
// only root can see, and the removal of one object that is not in use.

// ContainerLog is one container's log in docker.logs.sizes.
type ContainerLog struct {
	ID    string `json:"id"`
	Bytes int64  `json:"bytes"`
	// Limited says the container's own settings bound its log.
	Limited bool `json:"limited"`
}

// largeLog is the size from which docker.logs.sizes lists a log.
const largeLog = 50 << 20

var fullID = lazyre.New(`^[0-9a-f]{64}$`)

// logSizes sums the log files Docker writes for each container. Only their
// sizes leave the broker. The folder's name is Docker's answer to /info, and
// the files' names are made here.
func (d *Docker) logSizes(ctx context.Context, p json.RawMessage) (any, error) {
	var none struct{}
	if err := decodeParams(p, &none); err != nil {
		return nil, badParam("docker.logs.sizes takes no params")
	}
	var info struct{ DockerRootDir string }
	if err := d.getInto(ctx, "/info", nil, &info); err != nil {
		return nil, err
	}
	out := []ContainerLog{}
	if !filepath.IsAbs(info.DockerRootDir) || filepath.Clean(info.DockerRootDir) != info.DockerRootDir {
		return out, nil
	}
	var cs []struct {
		ID string `json:"Id"`
	}
	if err := d.getInto(ctx, "/containers/json", url.Values{"all": {"true"}}, &cs); err != nil {
		return nil, err
	}
	for _, c := range cs {
		if !fullID.MatchString(c.ID) {
			continue
		}
		dir := filepath.Join(info.DockerRootDir, "containers", c.ID)
		n := logFiles(dir, c.ID+"-json.log") + logFiles(filepath.Join(dir, "local-logs"), "container.log")
		if n < largeLog {
			continue
		}
		var in struct {
			HostConfig struct {
				LogConfig struct {
					Type   string
					Config map[string]string
				}
			}
		}
		if err := d.getInto(ctx, "/containers/"+c.ID+"/json", nil, &in); err != nil {
			continue // gone since
		}
		lc := in.HostConfig.LogConfig
		out = append(out, ContainerLog{ID: c.ID, Bytes: n, Limited: lc.Config["max-size"] != "" || lc.Type == "local"})
	}
	return out, nil
}

// logFiles is what the regular files directly in dir named name, name.1 and
// so on take.
func logFiles(dir, name string) (n int64) {
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		if e.Name() != name && !strings.HasPrefix(e.Name(), name+".") {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
			n += onDisk(fi)
		}
	}
	return n
}

// identityAPI is the first version whose images say where they came from.
const identityAPI = "v1.53"

// ImageBuilt is docker.images.built's answer.
type ImageBuilt struct {
	// Built: made on this computer, or nothing says that it was pulled.
	Built bool `json:"built"`
}

// imageBuilt says whether an image can be pulled again. A digest shows that
// only in Docker's older image store: the containerd store gives one to every
// image, so there Docker's own record counts, and without one the image is
// taken for built here.
func (d *Docker) imageBuilt(ctx context.Context, p json.RawMessage) (any, error) {
	var v struct {
		ID string `json:"id"`
	}
	if err := decodeParams(p, &v); err != nil {
		return nil, err
	}
	if !imageDigest.MatchString(v.ID) {
		return nil, badParam("id must be an image's full ID")
	}
	var in struct {
		RepoDigests []string
		Identity    *struct{ Build, Pull []json.RawMessage }
	}
	path := "/images/" + v.ID + "/json"
	resp, err := d.sendAPI(ctx, identityAPI, http.MethodGet, path, nil, nil, nil)
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
		b, err := readAll(resp.Body)
		if err != nil {
			return nil, err
		}
		if json.Unmarshal(b, &in) != nil {
			return nil, Errorf(CodeFailed, "docker: unexpected answer")
		}
	} else if err := d.getInto(ctx, path, nil, &in); err != nil { // an older Docker
		return nil, err
	}
	switch {
	case len(in.RepoDigests) == 0 || in.Identity != nil && len(in.Identity.Build) > 0:
		return ImageBuilt{Built: true}, nil
	case in.Identity != nil && len(in.Identity.Pull) > 0:
		return ImageBuilt{}, nil
	}
	var info struct{ DriverStatus [][]string }
	if err := d.getInto(ctx, "/info", nil, &info); err != nil {
		return nil, err
	}
	for _, kv := range info.DriverStatus {
		if len(kv) == 2 && kv[0] == "driver-type" && strings.Contains(kv[1], "containerd") {
			return ImageBuilt{Built: true}, nil
		}
	}
	return ImageBuilt{}, nil
}

// SpaceRemoveParams are docker.space.remove's params: an object as a preview
// showed it.
type SpaceRemoveParams struct {
	Kind string `json:"kind"` // image or container, by full ID, or volume
	ID   string `json:"id"`
	// Named allows a volume that somebody gave a name.
	Named bool `json:"named,omitempty"`
}

var imageDigest = lazyre.New(`^sha256:[0-9a-f]{64}$`)

// spaceRemove removes one object that nothing uses. Unlike docker.images.remove
// and its like it has no force, and it looks first: at an image's tags, whether
// a container runs, and whether a volume has a name and a user.
func (d *Docker) spaceRemove(ctx context.Context, p json.RawMessage) (any, error) {
	var v SpaceRemoveParams
	if err := decodeParams(p, &v); err != nil {
		return nil, err
	}
	if v.Named && v.Kind != "volume" {
		return nil, badParam("named is only for a volume")
	}
	no := url.Values{"force": {"false"}}
	switch v.Kind {
	case "image":
		if !imageDigest.MatchString(v.ID) {
			return nil, badParam("id must be an image's full ID")
		}
		return ok(d.removeImage(ctx, v.ID))
	case "container":
		if !fullID.MatchString(v.ID) {
			return nil, badParam("id must be a container's full ID")
		}
		// Its anonymous volumes stay, and are listed by themselves next.
		_, err := d.do(ctx, http.MethodDelete, "/containers/"+v.ID, url.Values{"force": {"false"}, "v": {"false"}})
		return ok(err)
	case "volume":
		if !ValidVolume(v.ID) {
			return nil, badParam("id must be a volume name")
		}
		var vol struct {
			Name   string
			Labels map[string]string
		}
		if err := d.getInto(ctx, "/volumes/"+esc(v.ID), nil, &vol); err != nil {
			return nil, err
		}
		if !v.Named && !AnonymousVolume(vol.Name, vol.Labels) {
			return nil, Errorf(CodeConflict, "docker: the volume has a name")
		}
		_, err := d.do(ctx, http.MethodDelete, "/volumes/"+esc(v.ID), no)
		return ok(err)
	}
	return nil, badParam("kind must be image, container or volume")
}

func ok(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

// removeImage takes an image's tags away one by one, since Docker removes an
// image with several only by force, which would also take one in use.
func (d *Docker) removeImage(ctx context.Context, id string) error {
	var cs []struct {
		ImageID string
	}
	if err := d.getInto(ctx, "/containers/json", url.Values{"all": {"true"}}, &cs); err != nil {
		return err
	}
	for _, c := range cs {
		if c.ImageID == id {
			return Errorf(CodeConflict, "docker: a container uses the image")
		}
	}
	var in struct {
		RepoTags []string
	}
	if err := d.getInto(ctx, "/images/"+id+"/json", nil, &in); err != nil {
		return err
	}
	if len(in.RepoTags) < 2 {
		_, err := d.do(ctx, http.MethodDelete, "/images/"+id, url.Values{"force": {"false"}})
		return err
	}
	for _, tag := range in.RepoTags {
		if !ValidImage(tag) {
			return Errorf(CodeFailed, "docker: unexpected tag")
		}
	}
	for _, tag := range in.RepoTags {
		if _, err := d.do(ctx, http.MethodDelete, "/images/"+tag, url.Values{"force": {"false"}}); err != nil {
			return err
		}
	}
	return nil
}

// AnonymousVolume says whether Docker made up the volume's name.
func AnonymousVolume(name string, labels map[string]string) bool {
	_, marked := labels["com.docker.volume.anonymous"]
	return fullID.MatchString(name) && (marked || len(labels) == 0)
}
