// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestUpgradeRoomRequestAdditionalCreators(t *testing.T) {
	create := &event.CreateEventContent{AdditionalCreators: []id.UserID{"@bob:example.org"}}

	body, err := json.Marshal(upgradeRoomRequest("12", create))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"new_version":"12","additional_creators":["@bob:example.org"]}`; string(body) != want {
		t.Errorf("v12 request = %s, want %s", body, want)
	}

	body, err = json.Marshal(upgradeRoomRequest("11", create))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"new_version":"11"}`; string(body) != want {
		t.Errorf("v11 request = %s, want %s", body, want)
	}

	if req := upgradeRoomRequest("12", nil); req.AdditionalCreators != nil {
		t.Errorf("nil create content gave additional creators %v", req.AdditionalCreators)
	}
}
