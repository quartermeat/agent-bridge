package main

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const gameNotesMaxBytes = 16 << 10

func defaultCaptainNotes(stateDir string) string {
	return filepath.Join(stateDir, "captain", "notes.md")
}

// readGameNotes retains the newest matching lines in their original order.
func readGameNotes(path, query string, limit, maxBytes int) (string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("notes are not a regular file")
	}
	query = strings.ToLower(query)
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	var lines []string
	size := 0
	for s.Scan() {
		line := s.Text()
		if query != "" && !strings.Contains(strings.ToLower(line), query) {
			continue
		}
		if len(line)+1 > maxBytes {
			line = line[len(line)+1-maxBytes:]
		}
		lines = append(lines, line)
		size += len(line) + 1
		for (limit > 0 && len(lines) > limit) || size > maxBytes {
			size -= len(lines[0]) + 1
			lines = lines[1:]
		}
	}
	if err := s.Err(); err != nil {
		return "", err
	}
	return strings.Join(lines, "\n"), nil
}
