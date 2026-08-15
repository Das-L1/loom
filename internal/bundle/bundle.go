// Package bundle carries a graph inside a copy of the loom executable, so a
// panel can be handed to someone as one file.
//
// The alternative was to generate a small main package and shell out to `go
// build`. That produces a tidier binary and was rejected anyway: it needs the Go
// toolchain on the machine doing the compiling, and the machine this runs on --
// a Proxmox node -- deliberately has no toolchain on it. Appending to a copy of
// the running binary needs nothing that is not already there, which is the
// difference between a feature that works on the host and one that works on the
// build container.
//
// The payload goes after the end of the executable image. Program loaders read
// the section table, not the file length, so trailing bytes are ignored and the
// copy runs exactly as the original does. This is the same trick a
// self-extracting archive uses. It does invalidate a code signature, which
// matters on platforms that require one and not on this one.
package bundle

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// magic marks a bundled binary. The version byte is part of it, so a future
// change to the layout is a different magic rather than a silent misread.
const magic = "LOOMAPP\x01"

// trailerLen is the fixed footer: the magic, then the payload length. Both live
// at the very end so they can be found by seeking backwards from EOF, without
// knowing anything about the executable format in front of them.
const trailerLen = len(magic) + 8

// ErrNoPayload reports that a file is a plain executable.
var ErrNoPayload = errors.New("no embedded graph")

// Write copies exe to out and appends payload, leaving out executable.
//
// The copy is written to a temporary file and renamed, so an interrupted build
// cannot leave a half-written binary sitting at the target path looking ready to
// run.
func Write(exe, out string, payload []byte) (err error) {
	src, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer src.Close()

	tmp := out + ".tmp"
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer func() {
		dst.Close()
		if err != nil {
			os.Remove(tmp)
		}
	}()

	// Copy only the executable itself. If exe is already a bundle -- rebuilding
	// a panel from a panel -- its old payload is dropped rather than stacked,
	// so a binary built twice is the same size as one built once.
	n, err := imageSize(exe)
	if err != nil {
		return err
	}
	if _, err = io.CopyN(dst, src, n); err != nil {
		return err
	}

	if _, err = dst.Write(payload); err != nil {
		return err
	}
	if _, err = dst.Write([]byte(magic)); err != nil {
		return err
	}
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(payload)))
	if _, err = dst.Write(size[:]); err != nil {
		return err
	}
	if err = dst.Close(); err != nil {
		return err
	}

	if err = os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, out)
}

// Read returns the payload embedded in path.
func Read(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	total := info.Size()
	if total < int64(trailerLen) {
		return nil, ErrNoPayload
	}

	trailer := make([]byte, trailerLen)
	if _, err := f.ReadAt(trailer, total-int64(trailerLen)); err != nil {
		return nil, err
	}
	if string(trailer[:len(magic)]) != magic {
		return nil, ErrNoPayload
	}

	size := int64(binary.BigEndian.Uint64(trailer[len(magic):]))
	start := total - int64(trailerLen) - size
	if size < 0 || start < 0 {
		return nil, fmt.Errorf("embedded graph claims %d bytes in a %d byte file", size, total)
	}

	payload := make([]byte, size)
	if _, err := f.ReadAt(payload, start); err != nil {
		return nil, err
	}
	return payload, nil
}

// Self returns the payload embedded in the running executable.
func Self() ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return Read(exe)
}

// imageSize is the length of path with any existing payload removed.
func imageSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	payload, err := Read(path)
	if errors.Is(err, ErrNoPayload) {
		return info.Size(), nil
	}
	if err != nil {
		return 0, err
	}
	return info.Size() - int64(trailerLen) - int64(len(payload)), nil
}
