// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPickleKeyExisting(t *testing.T) {
	key := bytes.Repeat([]byte{0xab}, 32)
	for _, tc := range []struct {
		name  string
		raw   []byte
		valid bool
	}{
		{"raw", key, true},
		{"hex", []byte(hex.EncodeToString(key) + "\n"), true},
		{"empty", nil, false},
		{"short", []byte("broken"), false},
		{"long raw", bytes.Repeat([]byte{0xab}, 64), false},
		{"long hex", []byte(hex.EncodeToString(append(key, key...))), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "pickle.key")
			if err := os.WriteFile(path, tc.raw, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := loadOrCreatePickleKey(path, nil)
			if tc.valid {
				if err != nil || !bytes.Equal(got, key) {
					t.Fatalf("load existing key: %v", err)
				}
			} else if err == nil {
				t.Fatal("accepted invalid key")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(after, tc.raw) {
				t.Fatalf("existing file changed: %v", err)
			}
		})
	}
}

func TestPickleKeyReadFailure(t *testing.T) {
	path := t.TempDir()
	if _, err := loadOrCreatePickleKey(path, nil); err == nil {
		t.Fatal("accepted a directory as a key")
	}
}

func TestPickleKeyConcurrentCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pickle.key")
	const count = 16
	keys := make([][]byte, count)
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() { keys[i], errs[i] = loadOrCreatePickleKey(path, nil) })
	}
	wg.Wait()
	stored, err := readPickleKey(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range count {
		if errs[i] != nil || !bytes.Equal(keys[i], stored) {
			t.Fatalf("creator %d: %v", i, errs[i])
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files remain: %v", err)
	}
}
