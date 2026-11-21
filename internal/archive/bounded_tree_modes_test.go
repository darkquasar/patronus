package archive

import "io/fs"

// fs mode bits for zip headers in the tree fixtures.
const (
	fsModeDir     = fs.ModeDir
	fsModeSymlink = fs.ModeSymlink
)

func fsMode(mode int64) fs.FileMode { return fs.FileMode(mode) }
