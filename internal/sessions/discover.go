package sessions

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
)

type SourceFile struct {
	Source, Path string
	Size, Mtime  int64
	// Root is the history location the file was found under; Kind records how
	// that location was chosen (see config.HistoryRoot).
	Root, Kind string
}

// Discover finds the transcript files in the history locations a run reads
// (see config.HistoryRoots), with the inventory of where they were found.
func Discover(locations map[string][]string) ([]collected.Inventory, []SourceFile) {
	inventory := []collected.Inventory{}
	files := []SourceFile{}
	for _, r := range config.HistoryRoots(locations) {
		source, root, kind := r.Source, r.Root, r.Kind
		count, size := int64(0), int64(0)
		entry := collected.Inventory{Source: source, Root: root, Kind: &kind, Status: collected.InventoryMissing, Files: &count, Bytes: &size}
		if _, e := os.ReadDir(root); e != nil {
			if !os.IsNotExist(e) {
				entry.Status = collected.InventoryPermissionError
			}
			inventory = append(inventory, entry)
			continue
		}
		entry.Status = collected.InventoryAccessible

		dirs := []string{"sessions", "archived_sessions"}
		if source == config.Copilot {
			dirs = []string{"session-state"}
		}
		if source == config.Claude {
			dirs = []string{"projects"}
		}
		for _, sub := range dirs {
			paths, err := transcriptPaths(filepath.Join(root, sub))
			if err != nil && !os.IsNotExist(err) {
				entry.Status = collected.InventoryPermissionError
			}
			for _, path := range paths {
				if source == config.Copilot && filepath.Base(path) != "events.jsonl" {
					continue
				}
				st, e := os.Stat(path)
				if e != nil {
					entry.Status = collected.InventoryPermissionError
					continue
				}
				count++
				size += st.Size()
				files = append(files, SourceFile{source, path, st.Size(), st.ModTime().UnixNano(), fsutil.Absolute(root), kind})
			}
		}
		if count == 0 && entry.Status == collected.InventoryAccessible {
			entry.Status = "no transcripts found (history index alone is insufficient)"
		}
		inventory = append(inventory, entry)
	}
	return inventory, files
}

// Peek is the working directory a transcript names in its first lines.
func Peek(path string) (string, error) {
	f, e := os.Open(path) // #nosec G304 -- a discovered transcript under an agent history root
	if e != nil {
		return "", e
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)
	for i := 0; i <= 80; i++ {
		line, e := r.ReadBytes('\n')
		if len(line) == 0 {
			break
		}
		var l, data logLine
		if decodeLenient(line, &l) == nil {
			cwd := l.Cwd
			if l.Payload != nil {
				cwd = l.Payload.Cwd
			}
			if l.Type == "session.start" {
				_ = decodeLenient(l.Data, &data)
				cwd = data.Context.Cwd
			}
			if cwd != "" {
				return cwd, nil
			}
		}
		if e != nil {
			break
		}
	}
	return "", nil
}

// transcriptPaths lists .jsonl files under root, siblings before descendants
// and each directory in name order, so equal duplicates resolve the same way
// on every machine.
func transcriptPaths(root string) ([]string, error) {
	paths := []string{}
	var firstErr error
	readDir := func(path string) []os.DirEntry {
		entries, e := os.ReadDir(path)
		if e != nil && firstErr == nil {
			firstErr = e
		}
		return entries
	}
	collect := func(path string) {
		for _, entry := range readDir(path) {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jsonl") {
				paths = append(paths, filepath.Join(path, entry.Name()))
			}
		}
	}
	collect(root)
	var walk func(string)
	walk = func(path string) {
		dirs := []string{}
		for _, entry := range readDir(path) {
			if entry.IsDir() {
				dirs = append(dirs, filepath.Join(path, entry.Name()))
			}
		}
		for _, dir := range dirs {
			collect(dir)
		}
		for _, dir := range dirs {
			walk(dir)
		}
	}
	walk(root)
	return paths, firstErr
}
