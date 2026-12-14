package github

import (
	"fmt"
	"io/fs"
	"path"
)

func openEmbedded(files fs.FS, dir, name, label string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, fmt.Errorf("%s: %w", label, fs.ErrInvalid)
	}
	file, err := files.Open(path.Join(dir, name))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	return file, nil
}
