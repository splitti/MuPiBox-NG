//go:build !cgo

package store

// Without cgo the SQLite driver only returns an error when it is used.
func classifySQLiteError(err error) error { return err }
