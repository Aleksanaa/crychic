// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type LocalCredentialProtection uint32

const (
	LocalCredentialProtectionUnknown LocalCredentialProtection = iota
	LocalCredentialProtectionDisabled
	LocalCredentialProtectionSystemStorage
)

func (s *Service) LocalCredentialProtection() LocalCredentialProtection {
	return LocalCredentialProtection(s.localCredentialProtection.Load())
}

type profileSecrets struct {
	SecretStore
	prefix string
}

func (s profileSecrets) Get(account string) (string, bool, error) {
	return s.SecretStore.Get(s.prefix + account)
}
func (s profileSecrets) Set(account, value string) error {
	return s.SecretStore.Set(s.prefix+account, value)
}
func (s profileSecrets) Delete(account string) error { return s.SecretStore.Delete(s.prefix + account) }

func secretsForProfile(dataDir string, store SecretStore) (SecretStore, error) {
	path := filepath.Join(dataDir, "secrets.id")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		id := make([]byte, 32)
		if _, err := rand.Read(id); err != nil {
			return nil, err
		}
		if _, err := publishNewFile(path, []byte(hex.EncodeToString(id))); err != nil {
			return nil, err
		}
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("read secure storage ID: %w", err)
	}
	value := strings.TrimSpace(string(raw))
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("invalid secure storage ID")
	}
	return profileSecrets{SecretStore: store, prefix: value + "/"}, nil
}

// publishNewFile makes complete contents visible without replacing an existing file.
func publishNewFile(path string, raw []byte) (bool, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crychic-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(raw); err != nil {
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Link(tmp.Name(), path); errors.Is(err, os.ErrExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}
