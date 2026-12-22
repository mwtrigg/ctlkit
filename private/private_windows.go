//go:build windows

package private

// CheckDir has nothing to check on Windows: the profile directory is private to
// the user by its ACL.
func CheckDir(string) error { return nil }
