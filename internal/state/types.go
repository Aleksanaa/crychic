// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"bytes"
	"slices"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli/database"
)

// PresenceState represents a Matrix user's reported presence.
type PresenceState uint8

const (
	PresenceUnknown PresenceState = iota
	PresenceOffline
	PresenceUnavailable // idle / away
	PresenceOnline
)

// SpaceKind distinguishes special virtual spaces on the left rail from Matrix spaces.
type SpaceKind uint8

const (
	SpaceHome SpaceKind = iota
	SpaceDMs
	SpaceMatrix
)

// Space represents an entry on the far-left Space Rail.
// Kept strictly comparable so reactive lists only update changed spaces.
type Space struct {
	ID         id.RoomID
	Kind       SpaceKind
	Name       string
	Abbr       string
	AvatarMXC  id.ContentURIString
	HasUnread  bool
	ColorIndex int
}

// RoomNotifyLevel is a room's notification setting, kept in the account's push rules.
type RoomNotifyLevel uint8

const (
	RoomNotifyDefault RoomNotifyLevel = iota
	RoomNotifyAll
	RoomNotifyMentions
	RoomNotifyMute
)

// Quiet reports whether ordinary messages in the room stay silent.
func (l RoomNotifyLevel) Quiet() bool {
	return l == RoomNotifyMentions || l == RoomNotifyMute
}

// Room holds the view state for a Matrix room or DM.
type Room struct {
	ID               id.RoomID
	CanonicalAlias   id.RoomAlias
	Name             string
	Abbr             string
	Topic            string
	AvatarMXC        id.ContentURIString
	DMUserID         id.UserID
	IsSpace          bool
	IsEncrypted      bool
	IsFavourite      bool
	IsLowPriority    bool
	NotifyLevel      RoomNotifyLevel
	IsBridged        bool
	UnreadMessages   int
	UnreadNotifs     int
	UnreadHighlights int
	MarkedUnread     bool
	SortingTimestamp time.Time
	PreviewSender    string
	PreviewText      string
	MemberCount      int
	ColorIndex       int
	PrevBatch        string
	CanPaginate      bool
	LoadingOlder     bool
}

// Invite is a pending room invitation. Room fields come from the invite's
// stripped state, which the inviting server supplies and nobody verifies.
type Invite struct {
	RoomID           id.RoomID
	Name             string
	Abbr             string
	CanonicalAlias   id.RoomAlias
	Topic            string
	AvatarMXC        id.ContentURIString
	ColorIndex       int
	IsSpace          bool
	IsDirect         bool
	IsEncrypted      bool
	Inviter          id.UserID
	InviterName      string
	InviterAvatarMXC id.ContentURIString
	Reason           string
	ReceivedAt       time.Time
}

// Reaction aggregates an emoji reaction on a message.
type Reaction struct {
	Key        string
	Count      int
	Reacted    bool
	OwnEventID id.EventID
}

// CustomEmoji represents a single custom emoji or sticker from an MSC2545 image pack.
type CustomEmoji struct {
	Shortcode string
	Body      string
	URL       id.ContentURIString
	MIME      string
	Width     int
	Height    int
	Size      int64
	Order     int
	HasOrder  bool
}

// CustomEmojiPack represents a Matrix MSC2545 custom emoji pack.
type CustomEmojiPack struct {
	ID        string
	Name      string
	AvatarMXC id.ContentURIString
	RoomID    id.RoomID // non-empty for room state packs
	StateKey  string    // state_key for room state packs
	Emojis    []CustomEmoji
}

// ReplyRef summarizes the message being replied to.
type ReplyRef struct {
	EventID         id.EventID
	Sender          id.UserID
	SenderName      string
	SenderAbbr      string
	SenderAvatarMXC id.ContentURIString
	Snippet         string
	ColorIndex      int
	Resolved        bool
}

// EditRef identifies the message currently being edited in the composer.
type EditRef struct {
	EventID  id.EventID
	RoomID   id.RoomID
	OrigBody string
}

// PinnedMessage represents a pinned event in a room's m.room.pinned_events list.
type PinnedMessage struct {
	EventID    id.EventID
	Sender     id.UserID
	SenderName string
	Snippet    string
	Timestamp  time.Time
	Resolved   bool
}

// Receipt represents a user's latest read receipt on an event.
type Receipt struct {
	UserID     id.UserID
	EventID    id.EventID
	Timestamp  time.Time
	Display    string
	Abbr       string
	AvatarMXC  id.ContentURIString
	ColorIndex int
}

// ReadPosition records the user's last read message and optional scrolled-up
// viewport anchor in a room.
type ReadPosition struct {
	EventID            id.EventID
	Timestamp          time.Time
	ScrollAnchorID     id.EventID // non-empty when the user left the room scrolled up
	ScrollAnchorOffset float32    // sub-row pixel offset past top of ScrollAnchorID
}

// Message represents a single timeline item in a room.
type Message struct {
	EventID          id.EventID
	RowID            database.EventRowID
	TimelineRowID    database.TimelineRowID
	TransactionID    string
	RoomID           id.RoomID
	Sender           id.UserID
	SenderName       string
	SenderAbbr       string
	SenderAvatarMXC  id.ContentURIString
	SenderColorIdx   int
	Timestamp        time.Time
	Body             string
	FormattedBody    string
	MsgType          string
	MediaMXC         id.ContentURIString
	MediaMime        string
	MediaFilename    string
	MediaWidth       int
	MediaHeight      int
	MediaSize        int64
	MediaFile        *event.EncryptedFileInfo
	IsSticker        bool
	ReplyTo          *ReplyRef
	Reactions        []Reaction
	Receipts         []Receipt
	IsEdited         bool
	EditedAt         time.Time
	IsRedacted       bool
	RedactedBySender id.UserID
	RedactedByName   string
	RedactedReason   string
	IsPending        bool
	SendError        string
	DecryptionError  string
	IsStatus         bool
	StatusAction     string
	StatusTarget     id.UserID
	StatusTargetName string
	StatusSuffix     string
	StatusGroup      []*Message
}

// Member represents a room participant in the right sidebar.
type Member struct {
	UserID      id.UserID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	PowerLevel  int
	RoleLabel   string
	ColorIndex  int
}

// AccountState summarizes the authenticated Matrix session.
type AccountState struct {
	Initialized         bool
	LoggedIn            bool
	Verified            bool
	VerificationChecked bool
	HasCrossSigning     bool
	HasSSSS             bool
	UserID              id.UserID
	DeviceID            id.DeviceID
	HomeserverURL       string
	DisplayName         string
	AvatarMXC           id.ContentURIString
	SyncStatus          string
	SyncError           string
}

// VerificationPhase is the step an interactive device verification is in.
type VerificationPhase uint8

const (
	VerificationIdle VerificationPhase = iota
	// VerificationIncoming: another device asked to verify; waiting for the user to accept.
	VerificationIncoming
	// VerificationWaiting: waiting for the other device to accept or to send its emoji.
	VerificationWaiting
	// VerificationShowQR: the other device can scan the QR code shown here.
	VerificationShowQR
	// VerificationConfirmScan: the other device scanned the QR code; the user
	// confirms that it reports success.
	VerificationConfirmScan
	// VerificationCompare: the user compares the emoji (or numbers) on both devices.
	VerificationCompare
	// VerificationConfirmed: the user confirmed a match; waiting for the other device.
	VerificationConfirmed
	// VerificationFinishing: this device was verified and now fetches its keys
	// from the other device.
	VerificationFinishing
	VerificationCancelled
)

// SASEmoji is one of the short authentication string emoji with its spec name.
type SASEmoji struct {
	Emoji       string
	Description string
}

// Verification is the single interactive verification shown to the user.
type Verification struct {
	TxnID    id.VerificationTransactionID
	Phase    VerificationPhase
	Incoming bool
	// DeviceID and DeviceName identify the other device once it is known.
	DeviceID   id.DeviceID
	DeviceName string
	// QRCode is the payload to show in VerificationShowQR.
	QRCode []byte
	// EmojiAvailable is false when the other device can only scan the QR code.
	EmojiAvailable bool
	// Emojis is empty when the other device only supports decimals.
	Emojis   []SASEmoji
	Decimals []int
	// CancelReason is a user-facing sentence, set in VerificationCancelled.
	CancelReason string
}

// Equal reports whether v and o render the same.
func (v Verification) Equal(o Verification) bool {
	return v.TxnID == o.TxnID && v.Phase == o.Phase && v.Incoming == o.Incoming &&
		v.DeviceID == o.DeviceID &&
		v.DeviceName == o.DeviceName && v.CancelReason == o.CancelReason &&
		bytes.Equal(v.QRCode, o.QRCode) && v.EmojiAvailable == o.EmojiAvailable &&
		slices.Equal(v.Emojis, o.Emojis) && slices.Equal(v.Decimals, o.Decimals)
}

// Active reports whether a verification is in progress and needs the user's attention.
func (v Verification) Active() bool {
	return v.Phase != VerificationIdle && v.Phase != VerificationCancelled
}

// SearchHit represents a local FTS or room message search result.
type SearchHit struct {
	RoomID     id.RoomID
	RoomName   string
	EventID    id.EventID
	SenderName string
	Body       string
	Timestamp  time.Time
}
