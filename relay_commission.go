package main

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const relayCommissionLimit = 64 << 10

var relayCommissionFetch = relayAPI

func relayCommissionBlob(ctx context.Context, sha string) ([]byte, error) {
	raw, err := relayCommissionFetch(ctx, "git/blobs/"+sha)
	if err != nil {
		return nil, err
	}
	var blob struct {
		SHA, Encoding string
		Size          int
		Content       string
	}
	if len(raw) > 2*relayCommissionLimit+1024 || json.Unmarshal(raw, &blob) != nil || blob.SHA != sha || blob.Encoding != "base64" || blob.Size < 1 || blob.Size > relayCommissionLimit {
		return nil, errors.New("invalid inbound Git blob")
	}
	content, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(blob.Content, "\n", ""))
	if err != nil || len(content) != blob.Size {
		return nil, errors.New("invalid inbound Git blob content")
	}
	digest := sha1.Sum(append([]byte(fmt.Sprintf("blob %d\x00", len(content))), content...))
	if fmt.Sprintf("%x", digest) != sha {
		return nil, errors.New("inbound Git blob hash mismatch")
	}
	return content, nil
}

func relayCommissionInput(path string, content []byte) error {
	if old, err := os.ReadFile(path); err == nil {
		if string(old) != string(content) {
			return fmt.Errorf("private commission input changed: %s", filepath.Base(path))
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".input-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0400); err == nil {
		_, err = f.Write(content)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// The relay lock serializes writers. Linking also refuses an unexpected
	// destination created after the earlier existence check.
	if err = os.Link(f.Name(), path); err != nil {
		return err
	}
	return pipeSyncDir(filepath.Dir(path))
}
