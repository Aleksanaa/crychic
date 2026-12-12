// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"path/filepath"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// roomKeysAction is the open room key dialog: an export, or an import of
// File.
type roomKeysAction struct {
	Import bool
	File   core.File
}

const roomKeysFileName = "crychic-keys.txt"

func (s *settingsState) securityStatusGroup(cx *core.Scope) core.Node {
	return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupStatus(cx) }, nil,
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityHomeserverConnection(cx) }, func() string {
			connection := s.app.matrix.HomeserverConnection(s.accountSnapshot().HomeserverURL)
			status := locales.SettingsSecurityPending(cx)
			switch connection.TLS {
			case matrix.HomeserverPlainHTTP:
				status = locales.SettingsSecurityConnectionPlain(cx)
			case matrix.HomeserverTLSUnconfirmed:
				status = locales.SettingsSecurityCertificatePending(cx)
			case matrix.HomeserverTLSVerified:
				status = locales.SettingsSecurityConnectionEncrypted(cx)
			case matrix.HomeserverTLSCertificateError:
				status = locales.SettingsSecurityCertificateError(cx)
			}
			if connection.Host != "" {
				return locales.SettingsSecurityConnectionSummary(cx, connection.Host, status)
			}
			return status
		}, nil, nil),
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsDevicesThisDevice(cx) }, func() string {
			switch s.accountSnapshot().DeviceVerification {
			case state.DeviceVerified:
				return locales.TrustVerified(cx)
			case state.DeviceUnverified:
				return locales.TrustUnverified(cx)
			default:
				return locales.SettingsSecurityPending(cx)
			}
		}, nil, nil),
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityCrossSigning(cx) }, func() string {
			account := s.accountSnapshot()
			if account.HasCrossSigning {
				return locales.SettingsSecurityCrossSigningSetUp(cx)
			}
			if account.VerificationChecked {
				return locales.SettingsSecurityCrossSigningNotSetUp(cx)
			}
			return locales.SettingsSecurityPending(cx)
		}, nil, nil),
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityLocalCredentials(cx) }, func() string {
			_ = s.app.rev.Get()
			if service := s.app.matrix; service != nil {
				switch service.LocalCredentialProtection() {
				case matrix.LocalCredentialProtectionSystemStorage:
					return locales.SettingsSecurityLocalCredentialsProtected(cx)
				case matrix.LocalCredentialProtectionDisabled:
					return locales.SettingsSecurityLocalCredentialsDisabled(cx)
				}
			}
			return locales.SettingsSecurityPending(cx)
		}, nil, nil),
	)
}

func (s *settingsState) roomKeysGroup(cx *core.Scope) core.Node {
	chevron := func() core.Node {
		return adwRowTrailingIcon(core.Icon{
			SVG: lucide.ChevronRight(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 15, Color: s.app.palette().Overlay1}
			},
		})
	}
	return s.app.adwPreferencesGroupFunc(cx,
		func() string { return locales.SettingsSecurityGroupRoomKeys(cx) },
		func() string { return locales.SettingsSecurityRoomKeysDesc(cx) },
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityExportKeys(cx) }, nil, chevron(), func() {
			s.app.roomKeysAction.Set(&roomKeysAction{})
		}),
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityImportKeys(cx) }, nil, chevron(), s.pickRoomKeyFile),
	)
}

func (s *settingsState) pickRoomKeyFile() {
	s.cx.PickFiles(core.PickFilesOptions{
		Title:  locales.SettingsSecurityChooseKeyFile(s.cx),
		Button: locales.CommonSelect(s.cx),
	}, func(files []core.File, err error) {
		if err != nil || len(files) == 0 || files[0].Path == "" {
			return
		}
		s.app.roomKeysAction.Set(&roomKeysAction{Import: true, File: files[0]})
	})
}

func (a *App) roomKeysDialog(cx *core.Scope) core.Node {
	pass := core.NewSignal(cx, "")
	confirm := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	var reqSeq uint64

	isImport := func() bool {
		t := a.roomKeysAction.Get()
		return t != nil && t.Import
	}
	closeDialog := func() {
		reqSeq++
		pass.Set("")
		confirm.Set("")
		busy.Set(false)
		errMsg.Set("")
		a.roomKeysAction.Set(nil)
	}
	fail := func(err error) {
		busy.Set(false)
		errMsg.Set(formatMatrixError(locales.For(cx), err))
	}

	exportKeys := func(seq uint64, passphrase string) {
		data, err := a.matrix.ExportRoomKeys(context.Background(), passphrase)
		cx.Post(func() {
			if seq != reqSeq {
				return
			}
			if err != nil {
				fail(err)
				return
			}
			cx.SaveFile(core.SaveOptions{Name: roomKeysFileName, MIME: "text/plain", Data: data}, func(saved bool, path string, err error) {
				if seq != reqSeq {
					return
				}
				switch {
				case err != nil:
					fail(err)
				case saved:
					closeDialog()
					a.showToast(locales.DlSavedToast(cx, filepath.Base(path)))
				default:
					busy.Set(false)
				}
			})
		})
	}
	importKeys := func(seq uint64, passphrase string, file core.File) {
		var imported, total int
		data, err := os.ReadFile(file.Path)
		if err == nil {
			imported, total, err = a.matrix.ImportRoomKeys(context.Background(), passphrase, data)
		}
		cx.Post(func() {
			if seq != reqSeq {
				return
			}
			if err != nil {
				fail(err)
				return
			}
			closeDialog()
			a.showToast(locales.RoomKeysImported(cx, strconv.Itoa(imported), total))
		})
	}

	submit := func() {
		t := a.roomKeysAction.Get()
		if t == nil || busy.Get() {
			return
		}
		p := pass.Get()
		switch {
		case p == "":
			errMsg.Set(locales.RoomKeysPassphraseEmpty(cx))
			return
		case !t.Import && p != confirm.Get():
			errMsg.Set(locales.RoomKeysPassphraseMismatch(cx))
			return
		case a.matrix == nil:
			return
		}
		reqSeq++
		seq := reqSeq
		busy.Set(true)
		errMsg.Set("")
		if t.Import {
			go importKeys(seq, p, t.File)
		} else {
			go exportKeys(seq, p)
		}
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.roomKeysAction.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if isImport() {
				return locales.SettingsSecurityImportKeys(cx)
			}
			return locales.SettingsSecurityExportKeys(cx)
		},
		Width: 400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 20, Right: 20, Top: 16, Bottom: 8}, Gap: 12},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							t := a.roomKeysAction.Get()
							switch {
							case t == nil:
								return ""
							case t.Import:
								return locales.RoomKeysImportDesc(cx, t.File.Name)
							default:
								return locales.RoomKeysExportDesc(cx)
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, LineHeight: 20, Color: a.palette().Subtext1}
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.RoomKeysPassphrase(cx) }, nil, pass, true, submit),
						core.Show{
							When: func() bool { return !isImport() },
							Then: func(cx *core.Scope) core.Node {
								return a.adwEntryRowFunc(cx, func() string { return locales.RoomKeysConfirmPassphrase(cx) }, nil, confirm, true, submit)
							},
						},
					),
					a.inlineError(errMsg),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string {
				switch {
				case isImport() && busy.Get():
					return locales.RoomKeysImporting(cx)
				case isImport():
					return locales.RoomKeysImport(cx)
				case busy.Get():
					return locales.RoomKeysExporting(cx)
				default:
					return locales.RoomKeysExport(cx)
				}
			}, adwButtonSuggested, submit),
		},
	})
}
