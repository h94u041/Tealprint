package verify

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// What a command left behind is part of what it did: a report, a picture, a build.
// TealPrint looks for itself instead of relying on anyone saying so, which is what
// keeps this working whatever the project makes.

const (
	maxProduced = 30    // files listed
	maxWalked   = 50000 // files and folders looked at
)

// notResults are folders whose changes say nothing about a result. Hidden folders never
// do: they are the tools' own (.git, .tig, .tealprint, .cache, .next…), and no list could
// name them all.
var notResults = map[string]bool{"node_modules": true, "vendor": true, "__pycache__": true, "venv": true}

// Produced lists the files under root changed since a moment, newest first, as
// paths relative to root with forward slashes.
func Produced(root string, since time.Time) []string {
	type found struct {
		path string
		at   time.Time
	}
	var files []found
	walked := 0
	// A file written just as the run started still counts: file times tick coarsely.
	since = since.Add(-50 * time.Millisecond)
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if walked++; walked > maxWalked {
			return fs.SkipAll
		}
		if d.IsDir() {
			if path != root && (notResults[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(since) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		files = append(files, found{filepath.ToSlash(rel), info.ModTime()})
		return nil
	})
	sort.Slice(files, func(i, j int) bool {
		if !files[i].at.Equal(files[j].at) {
			return files[i].at.After(files[j].at)
		}
		return files[i].path < files[j].path
	})
	if len(files) > maxProduced {
		files = files[:maxProduced]
	}
	if len(files) == 0 {
		return nil
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.path
	}
	return out
}
