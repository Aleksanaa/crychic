// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package icons

import (
	_ "embed"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

//go:embed house-solid.svg
var houseSolidSVG []byte

//go:embed users-solid.svg
var usersSolidSVG []byte

type lazySVG struct {
	once sync.Once
	svg  *core.SVG
}

func (l *lazySVG) get(raw []byte) *core.SVG {
	l.once.Do(func() {
		l.svg = core.MustParseSVG(raw)
	})
	return l.svg
}

var (
	cacheHouseSolid lazySVG
	cacheUsersSolid lazySVG
)

// HouseSolid returns the filled variant of the Home rail icon.
func HouseSolid() *core.SVG {
	return cacheHouseSolid.get(houseSolidSVG)
}

// UsersSolid returns the filled variant of the Contacts rail icon.
func UsersSolid() *core.SVG {
	return cacheUsersSolid.get(usersSolidSVG)
}
