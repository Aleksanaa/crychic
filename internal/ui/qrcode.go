// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

// qrQuietZone is the light border, in modules, that scanners need around a code.
const qrQuietZone = 4

// encodeQR encodes binary data as a QR code without quiet zone.
func encodeQR(data []byte) (*gozxing.BitMatrix, error) {
	// The writer takes a string and converts it to bytes in the given
	// charset; ISO-8859-1 maps each rune below 256 back to one byte.
	latin1 := make([]rune, len(data))
	for i, b := range data {
		latin1[i] = rune(b)
	}
	return qrcode.NewQRCodeWriter().Encode(string(latin1), gozxing.BarcodeFormat_QR_CODE, 0, 0, map[gozxing.EncodeHintType]any{
		gozxing.EncodeHintType_CHARACTER_SET: "ISO-8859-1",
		gozxing.EncodeHintType_MARGIN:        0,
	})
}

// qrCodeView draws data as a QR code with whole-point modules, so no seams
// appear between them, on a white card that also forms the quiet zone.
func (a *App) qrCodeView(cx *core.Scope, data []byte, label func() string, maxSide core.Points) core.Node {
	code, err := encodeQR(data)
	if err != nil {
		return core.Text{
			ContentFunc: func() string { return locales.QrCodeUnavailable(cx) },
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 13.5, Color: a.palette().Red, TextAlign: core.TextAlignCenter}
			},
		}
	}
	n := code.GetWidth()
	cell := max(1, int(maxSide)/(n+2*qrQuietZone))
	side := core.Points(cell * n)
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				AlignSelf:    core.AlignCenter,
				Padding:      core.All(core.Points(cell * qrQuietZone)),
				CornerRadius: 12,
				Background:   core.RGBA(0xffffff, 1),
				BorderWidth:  1,
				BorderColor:  a.palette().CardBorder,
			}
		},
		Children: []core.Node{
			core.Canvas{
				LabelFunc: label,
				Style:     core.Style{Width: core.Pt(side), Height: core.Pt(side)},
				Draw: func(d *core.Drawing, _ core.Size) {
					d.SetFillColor(core.RGBA(0x000000, 1))
					c := float32(cell)
					for y := range n {
						for x := 0; x < n; {
							if !code.Get(x, y) {
								x++
								continue
							}
							run := x
							for run < n && code.Get(run, y) {
								run++
							}
							d.FillRect(float32(x)*c, float32(y)*c, float32(run-x)*c, c)
							x = run
						}
					}
				},
			},
		},
	}
}
