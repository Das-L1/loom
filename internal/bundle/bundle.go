package bundle

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

const magic = "LOOMAPP\x01"

const trailerLen = len(magic) + 8

var ErrNoPayload = errors.New("no embedded graph")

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

func Self() ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return Read(exe)
}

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
