// Package library provides safe shared filesystem imports, scans, renames, and Jellyfin sidecars.
package library

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"

	"github.com/IvanPopov200/Constellarr/backend/internal/metadata"
)

const (
	ModeCopy = "copy"
	ModeMove = "move"
	ModeLink = "hardlink"

	nfoName   = "movie.nfo"
	tvShowNFO = "tvshow.nfo"
)

var (
	ErrTemplate = errors.New("library: unusable naming template")
	ErrUnsafe   = errors.New("library: unsafe path")
	ErrConflict = errors.New("library: destination already exists")
	ErrSource   = errors.New("library: unusable source file")
	ErrNoMedia  = errors.New("library: no video files to import")
	ErrMode     = errors.New("library: unsupported import mode")
	ErrEpisode  = errors.New("library: invalid episode data")
)

type Source struct {
	Name string
	Size int64
}

type Options struct {
	SourceRoot     string
	Root           string
	FolderTemplate string
	FileTemplate   string
	// Mode is "copy", "move", or "hardlink"; empty means copy.
	Mode     string
	Metadata metadata.Title
	Quality  string
	WriteNFO bool
	// Episode carries TV numbering and sidecars; nil imports a movie.
	Episode *Episode
	// Existing lists owned file paths below Root, relative or absolute.
	Existing []string
}

type File struct {
	// Path is relative to the import root.
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type Candidate struct {
	// Path is relative to the scan root.
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Title   string `json:"title"`
	Year    int    `json:"year"`
	IMDbID  string `json:"imdbId"`
	Quality string `json:"quality"`
}

// Import links or copies every usable video to its rendered destination and deletes the owned files it replaced.
func Import(ctx context.Context, opts Options, sources []Source) ([]File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := restoreInterrupted(opts); err != nil {
		return nil, err
	}
	p, err := buildPlan(opts, sources)
	if err != nil {
		return nil, err
	}
	srcRoot, err := os.OpenRoot(p.sourceRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: source root: %v", ErrSource, err)
	}
	defer srcRoot.Close()
	root, err := os.OpenRoot(p.root)
	if err != nil {
		return nil, fmt.Errorf("%w: library root: %v", ErrUnsafe, err)
	}
	defer root.Close()

	rec := &rollback{}
	var created []string
	fail := func(err error) ([]File, error) {
		rollbackRun(root, p, rec, created)
		return nil, err
	}

	for _, t := range p.targets {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if t.inPlace {
			continue
		}
		if t.existed {
			sum, err := hashFile(ctx, root, t.destRel)
			if err != nil {
				return fail(err)
			}
			t.destHash = sum
			if t.size == t.destSize {
				sourceSum, err := hashFile(ctx, srcRoot, t.srcRel)
				if err != nil {
					return fail(err)
				}
				if sourceSum == sum {
					continue
				}
			}
			if !t.owned {
				return fail(fmt.Errorf("%w: %s", ErrConflict, t.destRel))
			}
			t.replace = true
		}
		t.publish = true
	}

	for _, t := range p.targets {
		if !t.publish {
			continue
		}
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if err := stage(ctx, p, t, root, srcRoot, &created); err != nil {
			return fail(err)
		}
	}

	for _, t := range p.targets {
		if !t.publish {
			continue
		}
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if t.replace {
			sum, err := hashFile(ctx, root, t.destRel)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				t.replace = false
			case err != nil:
				return fail(err)
			case sum != t.destHash:
				return fail(fmt.Errorf("%w: %s changed during import", ErrConflict, t.destRel))
			default:
				if err := SetAside(root, t.destRel); err != nil {
					return fail(err)
				}
				rec.aside = append(rec.aside, t.destRel)
			}
		}
		if err := publishAt(root, t.tempRel, t.destRel); err != nil {
			if errors.Is(err, fs.ErrExist) {
				same, adoptErr := adoptExisting(ctx, root, t)
				if adoptErr != nil {
					return fail(adoptErr)
				}
				if same {
					root.Remove(t.tempRel)
					t.tempRel = ""
					continue
				}
				return fail(fmt.Errorf("%w: %s appeared during import", ErrConflict, t.destRel))
			}
			return fail(fmt.Errorf("library: publishing %s: %w", t.destRel, err))
		}
		t.tempRel = ""
		info, err := verifyFile(root, t.destRel, t.size)
		if err != nil {
			return fail(err)
		}
		rec.published = append(rec.published, publishedFile{t.destRel, info})
	}

	for _, sidecar := range p.sidecars {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if err := publishNFO(root, sidecar.rel, sidecar.data, rec); err != nil {
			return fail(err)
		}
	}

	for _, rel := range p.staleExisting() {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if _, err := root.Lstat(rel); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return fail(err)
		}
		if err := SetAside(root, rel); err != nil {
			return fail(err)
		}
		rec.aside = append(rec.aside, rel)
	}
	for _, rel := range slices.AppendSeq(rec.aside, maps.Keys(p.existing)) {
		Discard(root, rel)
	}

	files := make([]File, 0, len(p.targets))
	for _, t := range p.targets {
		if t.auxiliary {
			continue
		}
		files = append(files, File{Path: t.destRel, Size: t.size})
	}
	if p.mode == ModeMove {
		if err := deleteSources(srcRoot, p); err != nil {
			return files, err
		}
	}
	return files, nil
}

// restoreInterrupted puts back owned files that an import set aside before it was cut off.
func restoreInterrupted(opts Options) error {
	existing, err := existingPaths(opts.Root, opts.Existing)
	if err != nil || len(existing) == 0 {
		return err
	}
	root, err := os.OpenRoot(opts.Root)
	if err != nil {
		return fmt.Errorf("%w: library root: %v", ErrUnsafe, err)
	}
	defer root.Close()
	for rel := range existing {
		Restore(root, rel)
	}
	return nil
}

// Open returns a file below root, refusing paths that leave the root.
func Open(rootPath, name string) (*os.File, error) {
	if rootPath == "" {
		return nil, fmt.Errorf("%w: root must be configured", ErrUnsafe)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel, err := relWithinRoot(rootPath, name)
	if err != nil {
		return nil, err
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrUnsafe, name)
	}
	return f, nil
}

// Remove permanently deletes an owned file without following symbolic links, then the folders it left empty.
func Remove(rootPath, name string) error {
	if rootPath == "" {
		return fmt.Errorf("%w: root must be configured", ErrUnsafe)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return err
	}
	defer root.Close()
	rel, err := relWithinRoot(rootPath, name)
	if err != nil {
		return err
	}
	if err := verifyOwnedFile(root, rel); err != nil {
		return err
	}
	if err := root.Remove(rel); err != nil {
		return ExplainAccess(err, rel)
	}
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		if root.Remove(dir) != nil {
			break
		}
	}
	return nil
}

func verifyOwnedFile(root *os.Root, rel string) error {
	if err := verifyNoSymlinks(root, rel); err != nil {
		return err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular file", ErrUnsafe, rel)
	}
	return nil
}

// asideName is stable per path, so an import interrupted by a restart can find the file it set aside.
func asideName(rel string) string {
	sum := sha256.Sum256([]byte(rel))
	return path.Join(path.Dir(rel), fmt.Sprintf(".library-old-%x.tmp", sum[:16]))
}

// SetAside hides a file that an import replaces until Discard deletes it or Restore puts it back.
func SetAside(root *os.Root, rel string) error {
	if err := verifyOwnedFile(root, rel); err != nil {
		return err
	}
	Discard(root, rel)
	return ExplainAccess(root.Rename(rel, asideName(rel)), rel)
}

// ExplainAccess names the folder to fix when the disk, rather than the account, refuses a change to rel.
func ExplainAccess(err error, rel string) error {
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	return fmt.Errorf("library: Constellarr cannot change the folder %q on the server (%w). Your account is fine. Give user ID %d write access to that folder, then try again",
		path.Dir(rel), fs.ErrPermission, os.Geteuid())
}

// Restore puts a file set aside back without replacing a concurrent arrival.
func Restore(root *os.Root, rel string) {
	renameNoReplace(root, asideName(rel), rel)
}

// Discard deletes a file set aside once its replacement is in place.
func Discard(root *os.Root, rel string) {
	root.Remove(asideName(rel))
}

func rollbackRun(root *os.Root, p *plan, rec *rollback, created []string) {
	for i := len(rec.nfoWritten) - 1; i >= 0; i-- {
		removeIfSame(root, rec.nfoWritten[i])
	}
	for i := len(rec.published) - 1; i >= 0; i-- {
		removeIfSame(root, rec.published[i])
	}
	for i := len(rec.aside) - 1; i >= 0; i-- {
		Restore(root, rec.aside[i])
	}
	for _, t := range p.targets {
		if t.tempRel != "" {
			root.Remove(t.tempRel)
		}
	}
	for i := len(created) - 1; i >= 0; i-- {
		root.Remove(created[i])
	}
}
