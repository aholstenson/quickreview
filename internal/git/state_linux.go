package git

import (
	"io/fs"
	"syscall"
	"time"
)

// changeTime returns the time when the content or the metadata of a file
// changed. Programs cannot set this time.
func changeTime(info fs.FileInfo) time.Time {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(int64(st.Ctim.Sec), int64(st.Ctim.Nsec))
	}
	return info.ModTime()
}
