// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type testSecrets struct {
	values            map[string]string
	readErr, writeErr error
}

func (s *testSecrets) Get(name string) (string, bool, error) {
	value, ok := s.values[name]
	return value, ok, s.readErr
}
func (s *testSecrets) Set(name, value string) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	if s.values == nil {
		s.values = make(map[string]string)
	}
	s.values[name] = value
	return nil
}
func (s *testSecrets) Delete(name string) error { delete(s.values, name); return nil }

func TestSecurePickleKeyMigrationRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pickle.key")
	key := bytes.Repeat([]byte{0xab}, 32)
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatal(err)
	}
	store := &testSecrets{writeErr: errors.New("locked")}
	if _, err := loadOrCreatePickleKey(path, store); err == nil {
		t.Fatal("expected write failure")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, key) {
		t.Fatal("legacy key changed after failure")
	}
	store.writeErr = nil
	got, err := loadOrCreatePickleKey(path, store)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("migration: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("legacy key remains")
	}
	got, err = loadOrCreatePickleKey(path, store)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("restart: %v", err)
	}
	// A crash after the store write leaves a file that the next launch cleans up.
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreatePickleKey(path, store); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("interrupted migration was not completed")
	}
}

func TestSecurePickleKeyProfileIsolationAndMove(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	for _, dir := range []string{first, second} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	store := &testSecrets{}
	key, err := loadOrCreatePickleKey(filepath.Join(first, "pickle.key"), store)
	if err != nil {
		t.Fatal(err)
	}
	other, err := loadOrCreatePickleKey(filepath.Join(second, "pickle.key"), store)
	if err != nil || bytes.Equal(key, other) {
		t.Fatalf("profiles share a key: %v", err)
	}
	moved := filepath.Join(root, "moved")
	if err := os.Rename(first, moved); err != nil {
		t.Fatal(err)
	}
	got, err := loadOrCreatePickleKey(filepath.Join(moved, "pickle.key"), store)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("moved profile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(moved, "pickle.key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a plaintext key")
	}
}

func TestSecurePickleKeyFailurePreservesData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pickle.key")
	store := &testSecrets{readErr: errors.New("unavailable")}
	if _, err := loadOrCreatePickleKey(path, store); err == nil {
		t.Fatal("expected read failure")
	}
	if len(store.values) != 0 {
		t.Fatal("wrote after a read failure")
	}
	store.readErr = nil
	if err := os.WriteFile(filepath.Join(dir, "matrix.db"), []byte("existing database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreatePickleKey(path, store); err == nil {
		t.Fatal("replaced a missing key for existing data")
	}
	if len(store.values) != 0 {
		t.Fatal("generated a replacement key")
	}
}
