//go:build linux

package barrier

import "os"

func File(file *os.File) error { return file.Sync() }
