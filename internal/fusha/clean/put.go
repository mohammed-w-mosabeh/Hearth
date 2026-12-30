package clean

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Trash moves single files and folders to the desktop's trash for others who
// put something in their place.
type Trash struct {
	Top  string // the folder that all of them are in
	Home string // the trash in the user's home
}

// Put moves path to the trash. back puts it where it was, if that is free
// again. An error is a Reason or of the system.
func (t Trash) Put(path string) (back func() error, err error) {
	if !CleanPath(path) || !strings.HasPrefix(path, t.Top+"/") {
		return nil, Protected
	}
	w := &worker{req: Request{Home: t.Top, Trash: t.Home}}
	dir, err := openDir(t.Top, filepath.Dir(path))
	if err != nil {
		return nil, moved(err)
	}
	id, _, err := look(dir, filepath.Base(path))
	_ = unix.Close(dir)
	if err != nil {
		return nil, err
	}
	it := Item{ID: id, Path: path}
	if it.Trash, err = w.hold(it, func(string) error { return nil }); err != nil {
		return nil, err
	}
	return func() error { return w.restore(it) }, nil
}
