// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import "testing"

func TestDiagnosticLaunchIsOneShot(t *testing.T) {
	dir := t.TempDir()
	if got, err := TakeDiagnosticLaunch(dir); got || err != nil {
		t.Fatalf("without request: %v, %v", got, err)
	}
	if err := RequestDiagnosticLaunch(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := TakeDiagnosticLaunch(dir); !got || err != nil {
		t.Fatalf("first launch: %v, %v", got, err)
	}
	if got, err := TakeDiagnosticLaunch(dir); got || err != nil {
		t.Fatalf("second launch: %v, %v", got, err)
	}
}
