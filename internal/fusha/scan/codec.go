package scan

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// The snapshot file: a line that names the format, then gzip of varints and
// strings. Numbers are unsigned; a parent is stored as how far back it is.
const magic = "hearth fusha snapshot 1\n"

// Limits of a snapshot that is read.
const (
	maxRead    = 512 << 20 // bytes after unpacking
	maxReadN   = maxNodes
	maxNameLen = 255
	maxPathLen = 4096
	maxTypes   = 32
)

var errFormat = errors.New("scan: not a snapshot")

type encoder struct {
	w   *bufio.Writer
	buf [binary.MaxVarintLen64]byte
	err error
}

func (e *encoder) num(v int64) {
	if e.err == nil {
		_, e.err = e.w.Write(e.buf[:binary.PutUvarint(e.buf[:], uint64(max(v, 0)))])
	}
}

func (e *encoder) str(s string) {
	e.num(int64(len(s)))
	if e.err == nil {
		_, e.err = e.w.WriteString(s)
	}
}

// Encode writes s.
func Encode(w io.Writer, s *Snapshot) error {
	if _, err := io.WriteString(w, magic); err != nil {
		return err
	}
	z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	e := &encoder{w: bufio.NewWriterSize(z, 64<<10)}
	e.str(s.Root)
	if e.err == nil {
		_, e.err = e.w.Write(binary.AppendUvarint(nil, s.Dev))
	}
	for _, v := range []int64{s.Totals.Files, s.Totals.Dirs, s.Totals.Bytes, s.Totals.Errors, int64(numKinds)} {
		e.num(v)
	}
	for _, v := range s.Kinds {
		e.num(v)
	}
	e.num(int64(len(s.Nodes)))
	for i, n := range s.Nodes {
		if i > 0 { // the root's name is Root
			e.str(n.Name)
			e.num(int64(i) - int64(n.Parent))
		}
		e.num(int64(n.Kind))
		e.num(n.Bytes)
		e.num(n.Files)
		e.num(n.Newest)
	}
	e.num(int64(len(s.Projects)))
	for _, p := range s.Projects {
		e.num(int64(p.Node))
		git := int64(0)
		if p.Git {
			git = 1
		}
		e.num(git)
		e.num(int64(len(p.Types)))
		for _, t := range p.Types {
			e.str(t)
		}
	}
	e.num(int64(len(s.Units)))
	for _, u := range s.Units {
		e.num(int64(u.Node))
		e.num(int64(u.Project) + 1)
		e.str(u.Rule)
		e.num(u.Bytes)
		e.num(u.Shared)
	}
	if e.err != nil {
		return e.err
	}
	if err := e.w.Flush(); err != nil {
		return err
	}
	return z.Close()
}

type decoder struct {
	r   *bufio.Reader
	err error
}

// num reads a number of at most limit.
func (d *decoder) num(limit int64) int64 {
	if d.err != nil {
		return 0
	}
	v, err := binary.ReadUvarint(d.r)
	if err != nil || v > uint64(limit) { // #nosec G115 -- limits are positive
		d.err = errFormat
		return 0
	}
	return int64(v) // #nosec G115 -- at most limit
}

func (d *decoder) str(limit int64) string {
	b := make([]byte, d.num(limit))
	if d.err == nil {
		if _, err := io.ReadFull(d.r, b); err != nil {
			d.err = errFormat
		}
	}
	return string(b)
}

const huge = 1 << 62

// Decode reads a snapshot and checks it: whoever reads it may follow every
// index and join every name.
func Decode(r io.Reader) (*Snapshot, error) {
	head := make([]byte, len(magic))
	if _, err := io.ReadFull(r, head); err != nil || string(head) != magic {
		return nil, errFormat
	}
	z, err := gzip.NewReader(r)
	if err != nil {
		return nil, errFormat
	}
	d := &decoder{r: bufio.NewReaderSize(io.LimitReader(z, maxRead), 64<<10)}
	s := &Snapshot{Root: d.str(maxPathLen)}
	if d.err == nil && (!filepath.IsAbs(s.Root) || filepath.Clean(s.Root) != s.Root || strings.ContainsRune(s.Root, 0)) {
		return nil, errFormat
	}
	if d.err == nil {
		if s.Dev, err = binary.ReadUvarint(d.r); err != nil {
			return nil, errFormat
		}
	}
	s.Totals = Totals{Files: d.num(huge), Dirs: d.num(huge), Bytes: d.num(huge), Errors: d.num(huge)}
	kinds := d.num(int64(numKinds)) // an older version knew fewer
	for i := range kinds {
		s.Kinds[i] = d.num(huge)
	}
	count := d.num(maxReadN)
	if d.err != nil || count < 1 {
		return nil, errFormat
	}
	s.Nodes = make([]Node, 0, min(count, 4096))
	for i := range count {
		n := Node{Name: s.Root, Parent: -1}
		if i > 0 {
			n.Name = d.str(maxNameLen)
			back := d.num(i)
			if d.err != nil || back < 1 || n.Name == "" || n.Name == "." || n.Name == ".." || strings.ContainsAny(n.Name, "/\x00") {
				return nil, errFormat
			}
			n.Parent = int32(i - back) // #nosec G115 -- below maxReadN
		}
		n.Kind = Kind(d.num(int64(numKinds) - 1)) // #nosec G115 -- below numKinds
		n.Bytes, n.Files, n.Newest = d.num(huge), d.num(huge), d.num(huge)
		if d.err != nil {
			return nil, errFormat
		}
		s.Nodes = append(s.Nodes, n)
	}
	projects := d.num(count)
	for range projects {
		p := ProjectAt{Node: int32(d.num(count - 1)), Git: d.num(1) == 1} // #nosec G115 -- below maxReadN
		for range d.num(maxTypes) {
			p.Types = append(p.Types, d.str(32))
		}
		if d.err != nil {
			return nil, errFormat
		}
		s.Projects = append(s.Projects, p)
	}
	for range d.num(count) {
		u := Unit{Node: int32(d.num(count - 1)), Project: int32(d.num(projects)) - 1, Rule: d.str(64), Bytes: d.num(huge), Shared: d.num(huge)} // #nosec G115 -- below maxReadN
		if d.err != nil || u.Shared > u.Bytes {
			return nil, errFormat
		}
		if _, ok := FindRule(u.Rule); u.Rule != "" && !ok {
			return nil, fmt.Errorf("%w: unknown rule", errFormat)
		}
		s.Units = append(s.Units, u)
	}
	if d.err != nil {
		return nil, errFormat
	}
	// The end, and gzip's own checksum.
	if _, err := d.r.ReadByte(); !errors.Is(err, io.EOF) {
		return nil, errFormat
	}
	return s, nil
}
