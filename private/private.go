// Package private holds the two small file-safety helpers every ctl tool needs:
// a check that a state directory is the user's own, and a write that leaves only
// the owner able to read the result.
package private

import "os"

// WriteFile writes a file only its owner can read. An existing file is replaced
// rather than written into, so its looser mode or a symlink is not kept.
func WriteFile(path string, data []byte) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
