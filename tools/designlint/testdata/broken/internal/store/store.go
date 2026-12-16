package store

import "os"

func AtomicWriteFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}
