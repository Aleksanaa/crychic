// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// MSC3890 lets other clients, such as Element's session manager, see and
// switch whether a device shows notifications, through global account data
// named after the device. Element Web uses the stable name and Element iOS
// the unstable one, so both are written and either is read.
const (
	localNotificationSettingsStable   = "m.local_notification_settings."
	localNotificationSettingsUnstable = "org.matrix.msc3890.local_notification_settings."
)

type localNotificationSettings struct {
	IsSilenced bool `json:"is_silenced"`
}

func localNotificationSettingsTypes(deviceID id.DeviceID) []event.Type {
	return []event.Type{
		{Type: localNotificationSettingsStable + string(deviceID), Class: event.AccountDataEventType},
		{Type: localNotificationSettingsUnstable + string(deviceID), Class: event.AccountDataEventType},
	}
}

func (s *Service) ownDevice() (id.UserID, id.DeviceID) {
	if s.client == nil || s.client.Account == nil {
		return "", ""
	}
	return s.client.Account.UserID, s.client.Account.DeviceID
}

// DeviceNotificationsSilenced reports whether the account data silences this
// device's notifications; known is false while the account has none for it.
func (s *Service) DeviceNotificationsSilenced(ctx context.Context) (silenced, known bool) {
	userID, deviceID := s.ownDevice()
	if deviceID == "" {
		return false, false
	}
	for _, evtType := range localNotificationSettingsTypes(deviceID) {
		ad, err := s.client.DB.AccountData.GetGlobal(ctx, userID, evtType)
		if err != nil || ad == nil {
			continue
		}
		if silenced, ok := parseLocalNotificationSettings(ad); ok {
			return silenced, true
		}
	}
	return false, false
}

// SetDeviceNotificationsSilenced writes whether this device's notifications
// are silenced to the account data other clients read. Failures are logged
// as well as returned.
func (s *Service) SetDeviceNotificationsSilenced(ctx context.Context, silenced bool) error {
	_, deviceID := s.ownDevice()
	if deviceID == "" || s.client.Client == nil {
		return ErrClientUnavailable
	}
	content := localNotificationSettings{IsSilenced: silenced}
	for _, evtType := range localNotificationSettingsTypes(deviceID) {
		if err := s.client.Client.SetAccountData(ctx, evtType.Type, content); err != nil {
			s.log.Warn().Err(err).Str("type", evtType.Type).Msg("Failed to write device notification settings")
			return err
		}
	}
	return nil
}

// dispatchDeviceNotificationSettings applies a change of this device's
// silencing in a sync's account data directly to the shared preferences store.
func (s *Service) dispatchDeviceNotificationSettings(accountData map[event.Type]*database.AccountData) {
	_, deviceID := s.ownDevice()
	if s.prefs == nil || deviceID == "" || len(accountData) == 0 {
		return
	}
	for _, evtType := range localNotificationSettingsTypes(deviceID) {
		for t, ad := range accountData {
			if t.Type != evtType.Type || ad == nil {
				continue
			}
			if silenced, ok := parseLocalNotificationSettings(ad); ok {
				s.prefs.SetNotificationsEnabled(!silenced)
				return
			}
		}
	}
}

func parseLocalNotificationSettings(ad *database.AccountData) (silenced, ok bool) {
	var content localNotificationSettings
	if len(ad.Content) == 0 || json.Unmarshal(ad.Content, &content) != nil {
		return false, false
	}
	return content.IsSilenced, true
}

// deleteDeviceNotificationSettings removes this device's entries on logout,
// where the server supports MSC3391. Servers that delete them with the
// device make this a no-op, and a failure only leaves a stale entry.
func deleteDeviceNotificationSettings(ctx context.Context, cli *hicli.HiClient, log zerolog.Logger) {
	if cli.Account == nil || cli.Account.DeviceID == "" || cli.Client == nil ||
		cli.Client.HomeserverURL == nil || cli.Client.AccessToken == "" {
		return
	}
	userID, deviceID := cli.Account.UserID, cli.Account.DeviceID
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, evtType := range localNotificationSettingsTypes(deviceID) {
		u := cli.Client.BuildClientURL("unstable", "org.matrix.msc3391", "user", userID, "account_data", evtType.Type)
		if _, err := cli.Client.MakeRequest(ctx, http.MethodDelete, u, nil, nil); err != nil {
			log.Debug().Err(err).Str("type", evtType.Type).Msg("Could not delete device notification settings")
		}
	}
}
