// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "testing"

func TestParseSlashCommand(t *testing.T) {
	if name, args, ok := ParseSlashCommand("/me waves hello"); !ok || name != "me" || args != "waves hello" {
		t.Fatalf("got (%q, %q, %v)", name, args, ok)
	}
	if name, args, ok := ParseSlashCommand("/LEAVE"); !ok || name != "leave" || args != "" {
		t.Fatalf("got (%q, %q, %v)", name, args, ok)
	}
	if _, _, ok := ParseSlashCommand("//escaped slash"); ok {
		t.Fatalf("expected double-slash to not be parsed as command")
	}
	if _, _, ok := ParseSlashCommand("hello /me"); ok {
		t.Fatalf("expected mid-message slash to not be parsed as command")
	}
}

func TestFilterSlashCommands(t *testing.T) {
	all := FilterSlashCommands("")
	if len(all) != len(SlashCommands) {
		t.Fatalf("empty query returned %d, want %d", len(all), len(SlashCommands))
	}
	res := FilterSlashCommands("ki")
	if len(res) == 0 || res[0].Name != "kick" {
		t.Fatalf("expected kick first for query 'ki', got %+v", res)
	}
	res2 := FilterSlashCommands("ban")
	if len(res2) < 2 || res2[0].Name != "ban" {
		t.Fatalf("expected prefix 'ban' before substring 'unban', got %+v", res2)
	}
}
