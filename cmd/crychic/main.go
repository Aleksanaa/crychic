// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/ui"
)

func main() {
	dirs, err := config.ResolveDirs()
	if err != nil {
		fmt.Fprintf(os.Stderr, "crychic: failed to resolve directories: %v\n", err)
		os.Exit(1)
	}

	log := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).
		With().
		Timestamp().
		Logger().
		Level(zerolog.InfoLevel)

	prefs := config.LoadPreferences(dirs.Config)

	cacheStore, err := cache.Open(filepath.Join(dirs.Cache, "cache.db"), int64(prefs.MediaCacheMB)*1024*1024)
	if err != nil {
		log.Error().Err(err).Msg("Failed to open cache database")
		os.Exit(1)
	}
	defer func() { _ = cacheStore.Close() }()

	store := state.NewStore()
	app := ui.NewApp(dirs, prefs, store, cacheStore)

	svc, err := matrix.NewService(dirs, log, store, cacheStore, app.NotifyStateChanged)
	if err != nil {
		log.Error().Err(err).Msg("Failed to initialize Matrix service")
		os.Exit(1)
	}
	defer svc.Stop()
	defer app.FlushReadPositions()
	lastRoom := prefs.LastRoom
	if r := prefs.LastSpaceRooms[prefs.LastSpace]; r != "" {
		lastRoom = r
	}
	svc.SetPreferredSelection(id.RoomID(prefs.LastSpace), id.RoomID(lastRoom))
	if err := svc.LoadLocal(context.Background()); err != nil {
		log.Warn().Err(err).Msg("Local session preload warning")
	}

	app.BindMatrix(svc, func() {
		go func() {
			if err := svc.Start(context.Background()); err != nil {
				log.Warn().Err(err).Msg("Matrix startup warning")
			}
		}()
	})

	nsgo.Run(func(cx *core.Scope) core.Node {
		return app.Root(cx)
	})
}
