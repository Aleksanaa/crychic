// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package crychic

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var rawVersion string

// Version is the application version loaded from VERSION.
var Version = strings.TrimSpace(rawVersion)
