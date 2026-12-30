package updwhy

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// NotesFile is where the notes worker leaves what it found in a package.
const NotesFile = "notes.json"

// Notes are the texts about its changes that a package carries.
type Notes struct {
	Changelog string `json:"changelog"`
	News      string `json:"news"` // NEWS.Debian: what a user must know
}

const maxNotes = 2 << 20 // of each, unpacked; the newest entries come first

// NotesWorker is "hearthd updates-notes DEB NAME". It writes into the folder
// it was started in.
func NotesWorker(ctx context.Context, deb, name string) error {
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() {
		_ = w.CloseWithError(safeexec.RunTo(ctx, w, "dpkg-deb-files", "--fsys-tarfile", deb))
		close(done)
	}()
	n, err := readNotes(r, name)
	_ = r.CloseWithError(errors.New("read"))
	<-done
	if err != nil {
		return err
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	return os.WriteFile(NotesFile, b, 0o600)
}

func readNotes(r io.Reader, name string) (*Notes, error) {
	out := &Notes{}
	t := tar.NewReader(r)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		dir, file := path.Split(path.Clean("/" + h.Name))
		if h.Typeflag != tar.TypeReg || dir != "/usr/share/doc/"+name+"/" {
			continue
		}
		into := &out.Changelog
		switch strings.TrimSuffix(file, ".gz") {
		case "changelog.Debian":
		case "changelog": // of a package that is Debian's own
			if out.Changelog != "" {
				continue
			}
		case "NEWS.Debian":
			into = &out.News
		default:
			continue
		}
		var in io.Reader = t
		if strings.HasSuffix(file, ".gz") {
			z, err := gzip.NewReader(t)
			if err != nil {
				continue
			}
			in = z
		}
		b, err := io.ReadAll(io.LimitReader(in, maxNotes)) // a bomb stops here
		if err == nil || len(b) > 0 {
			*into = strings.ToValidUTF8(string(b), "�")
		}
	}
}
