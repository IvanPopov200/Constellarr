package library

import (
	"fmt"
	"os"
	"path"
	"sort"
)

// Adopt verifies an existing file below root so it can be registered where it is; nothing on disk changes.
func Adopt(rootPath, name string) (File, error) {
	if rootPath == "" {
		return File{}, fmt.Errorf("%w: root must be configured", ErrUnsafe)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return File{}, fmt.Errorf("%w: the library folder cannot be opened", ErrSource)
	}
	defer root.Close()
	rel, err := relWithinRoot(rootPath, name)
	if err != nil {
		return File{}, err
	}
	if err := verifyNoSymlinks(root, rel); err != nil {
		return File{}, err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return File{}, fmt.Errorf("%w: the file %s is not present", ErrSource, rel)
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return File{}, fmt.Errorf("%w: the file %s is empty or not a regular file", ErrSource, rel)
	}
	return File{Path: rel, Size: info.Size()}, nil
}

// VideoFiles lists the non-sample videos directly inside one folder below root.
func VideoFiles(rootPath, dir string) ([]string, error) {
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel := "."
	if dir != "" && dir != "." {
		if rel, err = relWithinRoot(rootPath, dir); err != nil {
			return nil, err
		}
	}
	handle, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	entries, err := handle.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var videos []string
	for _, entry := range entries {
		name := path.Join(rel, entry.Name())
		if entry.Type().IsRegular() && isVideo(name) && !isSampleOrTrailer(name) {
			videos = append(videos, name)
		}
	}
	sort.Strings(videos)
	return videos, nil
}
