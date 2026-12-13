package library

import (
	"os"

	"golang.org/x/sys/unix"
)

// adviseRandomAccess disables kernel readahead for a file whose tags are read
// with a few small positioned reads. On a CIFS mount readahead otherwise
// transferred several times the bytes actually needed per audio file.
func adviseRandomAccess(f *os.File) {
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_RANDOM)
}
