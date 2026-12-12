// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"maunium.net/go/mautrix/event/cmdschema"

	"crychic/internal/matrix"
)

// botCommandUsage lists cmd's parameters in the order they are typed:
// named options first, then positional parameters in schema order.
func botCommandUsage(cmd matrix.BotCommand) string {
	if cmd.EventContent == nil {
		return ""
	}
	var required, optional []string
	for _, p := range cmd.Parameters {
		if p == nil || p.Schema == nil {
			continue
		}
		placeholder := "{" + p.Key + "}"
		if p.Schema.SchemaType == cmdschema.SchemaTypeArray {
			placeholder = "<{" + p.Key + "…}>"
		}
		if !p.Optional || p.Key == cmd.TailParam {
			required = append(required, placeholder)
			continue
		}
		if p.Schema.SchemaType != cmdschema.SchemaTypeArray && p.Schema.AllowsPrimitive(cmdschema.PrimitiveTypeBoolean) {
			optional = append(optional, "[--"+p.Key+"]")
		} else {
			optional = append(optional, "[--"+p.Key+"="+placeholder+"]")
		}
	}
	return strings.Join(append(optional, required...), " ")
}
