package admission

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
)

// maxSidecarBytes bounds every operator-written or sidecar file read here.
const maxSidecarBytes = 1 << 20

// readSidecar reads a small regular file. It opens without blocking and refuses
// anything that is not a regular file, so a FIFO or device placed at the path of
// an override, signal or configuration file cannot stall a sensor, and a huge
// file cannot be pulled into memory. A missing file is reported as os.ErrNotExist.
func readSidecar(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file: " + path)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSidecarBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSidecarBytes {
		return nil, errors.New("file is larger than 1 MiB: " + path)
	}
	return raw, nil
}

// decodeOne decodes exactly one JSON document. Anything after it, such as a
// second document or stray text, is an error: a policy file must not be
// half-read, because the unread part could be the restriction.
func decodeOne(raw []byte, v any, strict bool) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON document")
	}
	return nil
}
