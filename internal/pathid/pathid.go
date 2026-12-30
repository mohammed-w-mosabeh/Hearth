// Package pathid tells whether a path still holds the file it did before.
package pathid

import "golang.org/x/sys/unix"

// Born is when the file at path was created, in nanoseconds, or 0 where
// the file system does not keep that. A link is not followed. Device and
// inode number alone do not identify a file: a file system can give the
// number of a removed file at once to a new one.
func Born(path string) int64 {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &st); err != nil || st.Mask&unix.STATX_BTIME == 0 {
		return 0
	}
	return st.Btime.Sec*1e9 + int64(st.Btime.Nsec)
}
