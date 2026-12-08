// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package icons

import "testing"

func TestIconsParse(t *testing.T) {
	for name, fn := range map[string]func() any{
		"HouseSolid": func() any { return HouseSolid() },
		"UsersSolid": func() any { return UsersSolid() },
	} {
		t.Run(name, func(t *testing.T) {
			if fn() == nil {
				t.Fatalf("%s returned nil", name)
			}
		})
	}
}
