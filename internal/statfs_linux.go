//go:build linux

package internal

import "golang.org/x/sys/unix"

type fsStat struct {
	blocks, bfree, bavail, bsize uint64
}

func statfsFor(path string) (fsStat, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return fsStat{}, err
	}
	return fsStat{
		blocks: st.Blocks,
		bfree:  st.Bfree,
		bavail: st.Bavail,
		bsize:  uint64(st.Bsize),
	}, nil
}
