package filebackup

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite" // reads restored databases
)

const (
	maxUnpack   = 512 << 20
	contentTime = time.Minute
)

// broken reads a database or an archive through, by what it is and not by its
// name. What it cannot judge is not broken.
func broken(ctx context.Context, path string) bool {
	ctx, stop := context.WithTimeout(ctx, contentTime)
	defer stop()
	f, err := os.Open(path) // #nosec G304 -- a restored file in Hearth's own folder
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var head [16]byte
	n, _ := io.ReadFull(f, head[:])
	switch {
	case string(head[:n]) == "SQLite format 3\x00":
		return brokenDB(ctx, path)
	case bytes.HasPrefix(head[:n], []byte("PK\x03\x04")):
		return brokenZip(ctx, path)
	case bytes.HasPrefix(head[:n], []byte{0x1f, 0x8b, 8}):
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return false
		}
		z, err := gzip.NewReader(f)
		if err != nil {
			return false
		}
		return unsound(drain(ctx, z, maxUnpack))
	}
	return false
}

func unsound(err error) bool {
	return errors.Is(err, gzip.ErrChecksum) || errors.Is(err, zip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF)
}

// drain reads r through, up to most bytes.
func drain(ctx context.Context, r io.Reader, most int64) error {
	for most > 0 && ctx.Err() == nil {
		n, err := io.CopyN(io.Discard, r, min(most, 4<<20))
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		most -= n
	}
	return nil
}

func brokenZip(ctx context.Context, path string) bool {
	z, err := zip.OpenReader(path)
	if err != nil {
		return false // it only began like one
	}
	defer func() { _ = z.Close() }()
	left := int64(maxUnpack)
	for _, f := range z.File {
		size := int64(min(f.UncompressedSize64, maxUnpack)) // #nosec G115 -- capped
		if f.Flags&1 != 0 || size > left {                  // encrypted, or a bomb
			continue
		}
		left -= size
		r, err := f.Open()
		if err != nil {
			continue
		}
		err = drain(ctx, r, size+1)
		_ = r.Close()
		if unsound(err) {
			return true
		}
	}
	return false
}

func brokenDB(ctx context.Context, path string) bool {
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: "mode=ro&immutable=1"}).String())
	if err != nil {
		return false
	}
	defer func() { _ = db.Close() }()
	var said string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&said); err != nil {
		text := err.Error()
		return ctx.Err() == nil && (strings.Contains(text, "malformed") || strings.Contains(text, "not a database"))
	}
	return said != "ok"
}
