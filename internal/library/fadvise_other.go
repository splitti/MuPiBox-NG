//go:build !linux

package library

import "os"

func adviseRandomAccess(*os.File) {}
