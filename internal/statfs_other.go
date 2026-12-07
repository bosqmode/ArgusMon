//go:build !linux

package internal

type fsStat struct {
	blocks, bfree, bavail, bsize uint64
}

func statfsFor(path string) (fsStat, error) {
	return fsStat{}, errUnsupported
}
