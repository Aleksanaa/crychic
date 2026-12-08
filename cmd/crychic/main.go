// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/ui"
	"crychic/internal/uiprof"
)

func main() {
	traceFlag := flag.Bool("trace", false, "record UI/user flight trace JSONL for glitch analysis (or set CRYCHIC_TRACE=1)")
	traceOut := flag.String("trace-out", "", "optional output path for the UI flight trace JSONL")
	flag.Parse()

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

	var prof *uiprof.Recorder
	traceEnv := strings.TrimSpace(os.Getenv("CRYCHIC_TRACE"))
	if *traceFlag || *traceOut != "" || (traceEnv != "" && traceEnv != "0" && strings.ToLower(traceEnv) != "false") {
		var pErr error
		prof, pErr = uiprof.Open(dirs.Cache, *traceOut)
		if pErr != nil {
			log.Warn().Err(pErr).Msg("Failed to open UI trace recorder")
		} else {
			log.Info().Str("path", prof.Path()).Msg("UI trace recording enabled")
			defer func() {
				counts, anomalies := prof.Summary()
				_ = prof.Close()
				log.Info().
					Str("path", prof.Path()).
					Interface("counts", counts).
					Interface("anomalies", anomalies).
					Msg("UI trace saved")
			}()
		}
	}

	prefs := config.LoadPreferences(dirs.Config)

	cacheStore, err := cache.Open(filepath.Join(dirs.Cache, "cache.db"), int64(prefs.MediaCacheMB)*1024*1024)
	if err != nil {
		log.Error().Err(err).Msg("Failed to open cache database")
		os.Exit(1)
	}
	defer func() { _ = cacheStore.Close() }()

	store := state.NewStore()
	app := ui.NewApp(dirs, prefs, store, cacheStore)
	app.SetProfiler(prof)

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
	prof.Record(uiprof.ActorUI, "startup.local_db_loaded", lastRoom, map[string]any{
		"last_space": prefs.LastSpace,
		"last_room":  lastRoom,
	})

	app.BindMatrix(svc, func() {
		prof.Record(uiprof.ActorUI, "startup.matrix_sync_start", lastRoom, nil)
		go func() {
			if err := svc.Start(context.Background()); err != nil {
				log.Warn().Err(err).Msg("Matrix startup warning")
			}
		}()
	})

	windowOpts := []nsgo.Option{nsgo.WindowFrame(core.WindowFrame{
		X:      core.Points(prefs.WindowX),
		Y:      core.Points(prefs.WindowY),
		Move:   prefs.WindowPlaced,
		Width:  core.Points(prefs.WindowWidth),
		Height: core.Points(prefs.WindowHeight),
	})}
	if prefs.WindowMaximized {
		windowOpts = append(windowOpts, nsgo.WindowMaximized())
	}
	nsgo.Run(func(cx *core.Scope) {
		nsgo.SetMainView(cx, app.Root)
		app.InstallTray(cx)
	}, windowOpts...)
	app.FlushPreferences()
}
