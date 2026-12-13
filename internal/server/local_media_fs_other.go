//go:build !linux

package server

import (
	"errors"
	"os"
)

func openLocalMediaAt(*os.File, string, uint64) (*os.File, error) {
	return nil, errors.New("Die lokale Dateiverwaltung benötigt Linux")
}

func removeLocalMedia(*os.File, string, func() error) (int, error) {
	return 0, errors.New("Die lokale Dateiverwaltung benötigt Linux")
}

func openLocalMediaDirectory(root *os.File, relative string) (*os.File, error) {
	return openLocalMediaAt(root, relative, 0)
}

func statLocalMediaEntry(*os.File, string) (os.FileInfo, error) {
	return nil, errors.New("Die lokale Dateiverwaltung benötigt Linux")
}
