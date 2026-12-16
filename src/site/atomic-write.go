package site

import (
	"os"
	"path/filepath"
)

// writeFileAtomic replaces fileName with data so readers see either the old or the new content, never a partial file.
func writeFileAtomic(fileName string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(fileName)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(fileName)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	return os.Rename(tmpName, fileName)
}
