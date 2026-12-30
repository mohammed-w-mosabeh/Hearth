package clean

import (
	"crypto/sha1" // #nosec G505 -- Git's own format
	"encoding/binary"
)

// index is a Git index, version 2, that tracks one file.
func index(name string) []byte {
	b := []byte("DIRC")
	b = binary.BigEndian.AppendUint32(b, 2)
	b = binary.BigEndian.AppendUint32(b, 1)
	entry := make([]byte, 24)
	entry = binary.BigEndian.AppendUint32(entry, 0o100644)
	entry = append(entry, make([]byte, 12)...)                            // uid, gid, size
	entry = append(entry, make([]byte, 20)...)                            // object
	entry[59] = 1                                                         // not the null object
	entry = binary.BigEndian.AppendUint16(entry, uint16(len(name)&0xfff)) // #nosec G115 -- short
	entry = append(entry, name...)
	entry = append(entry, make([]byte, 8-len(entry)%8)...)
	b = append(b, entry...)
	sum := sha1.Sum(b) // #nosec G401 -- Git's own format
	return append(b, sum[:]...)
}
