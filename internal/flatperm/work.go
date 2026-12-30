package flatperm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// hearthd cannot write to home from its sandbox. So the one file a change is
// about is written by "hearthd flatpak-override", started in a unit of the
// user's own, from a request in Hearth's own folder.

// request asks for one override file to be written, if it still is what it
// was when the change was worked out.
type request struct {
	Data   string  `json:"data"` // the user's data folder
	App    string  `json:"app"`
	Before *string `json:"before"`
	After  *string `json:"after"` // nil: no file
}

// Codes the worker prints.
const (
	codeOK      = "ok"
	codeChanged = "changed" // the file is not what it was
	codeLink    = "link"    // the file is a link, for example of a dotfile manager
	codeFailed  = "failed"
)

// Work does the request in file and prints how it went.
func Work(file string, out io.Writer) error {
	b, err := os.ReadFile(file) // #nosec G304 -- hearthd's own request
	if err != nil {
		return err
	}
	var q request
	if err := json.Unmarshal(b, &q); err != nil {
		return err
	}
	code, err := write(q)
	if err != nil {
		code = codeFailed
		_, _ = fmt.Fprintln(os.Stderr, "flatpak override:", err)
	}
	_, err = fmt.Fprintln(out, code)
	return err
}

func write(q request) (code string, err error) {
	if !validApp(q.App) || !filepath.IsAbs(q.Data) {
		return "", errors.New("bad request")
	}
	if q.After != nil {
		if _, err := parseKeyfile([]byte(*q.After)); err != nil {
			return "", err
		}
	}
	dir := filepath.Join(q.Data, "flatpak/overrides")
	if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- as Flatpak makes it
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	mode := os.FileMode(0o644) // as Flatpak writes it
	st, err := root.Lstat(q.App)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if q.Before != nil {
			return codeChanged, nil
		}
	case err != nil:
		return "", err
	case st.Mode()&os.ModeSymlink != 0:
		return codeLink, nil
	case !st.Mode().IsRegular():
		return "", errNotKeyfile
	default:
		now, err := root.ReadFile(q.App)
		if err != nil {
			return "", err
		}
		if q.Before == nil || string(now) != *q.Before {
			return codeChanged, nil
		}
		mode = st.Mode().Perm()
	}
	if q.After == nil {
		if q.Before == nil {
			return codeOK, nil
		}
		return codeOK, root.Remove(q.App)
	}
	tmp := ".hearth-" + q.App
	_ = root.Remove(tmp)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Remove(tmp) }()
	if _, err = f.WriteString(*q.After); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	return codeOK, root.Rename(tmp, q.App)
}

// lastWord is what the worker printed.
func lastWord(out string) string {
	f := strings.Fields(out)
	if len(f) == 0 {
		return codeFailed
	}
	return f[len(f)-1]
}
