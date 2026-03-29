// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

// Package slidingsync implements MSC4186 Simplified Sliding Sync types and logic.
package slidingsync

import "encoding/json"

// Request is the top-level sliding sync request body as defined by MSC4186.
type Request struct {
	ConnID            string                       `json:"conn_id,omitempty"`
	Pos               string                       `json:"pos,omitempty"`
	TxnID             string                       `json:"txn_id,omitempty"`
	Timeout           int                          `json:"timeout,omitempty"`
	Lists             map[string]RequestList       `json:"lists,omitempty"`
	RoomSubscriptions map[string]RoomSubscription  `json:"room_subscriptions,omitempty"`
	UnsubscribeRooms  []string                     `json:"unsubscribe_rooms,omitempty"`
	Extensions        RequestExtensions            `json:"extensions,omitempty"`
}

// RequestList defines a room list subscription within a sliding sync request.
type RequestList struct {
	Ranges          [][2]int64        `json:"ranges"`
	Sort            []string          `json:"sort,omitempty"`
	RequiredState   [][2]string       `json:"required_state,omitempty"`
	TimelineLimit   *int64            `json:"timeline_limit,omitempty"`
	Filters         *RequestFilters   `json:"filters,omitempty"`
	BumpEventTypes  []string          `json:"bump_event_types,omitempty"`
	SlowGetAllRooms *bool             `json:"slow_get_all_rooms,omitempty"`
	IncludeOldRooms *IncludeOldRooms  `json:"include_old_rooms,omitempty"`
}

// RequestFilters are MSC4186 room list filters used to narrow down which rooms
// appear in a given list subscription.
type RequestFilters struct {
	IsDM         *bool     `json:"is_dm,omitempty"`
	Spaces       []string  `json:"spaces,omitempty"`
	IsEncrypted  *bool     `json:"is_encrypted,omitempty"`
	IsInvite     *bool     `json:"is_invite,omitempty"`
	RoomTypes    []*string `json:"room_types,omitempty"`     // null element means the default room type
	NotRoomTypes []*string `json:"not_room_types,omitempty"` // null element means the default room type
	RoomNameLike string    `json:"room_name_like,omitempty"`
	Tags         []string  `json:"tags,omitempty"`
	NotTags      []string  `json:"not_tags,omitempty"`
}

// IncludeOldRooms specifies how to handle rooms the user has previously left.
type IncludeOldRooms struct {
	TimelineLimit *int64      `json:"timeline_limit,omitempty"`
	RequiredState [][2]string `json:"required_state,omitempty"`
}

// RoomSubscription defines an explicit subscription to a specific room.
type RoomSubscription struct {
	RequiredState   [][2]string      `json:"required_state,omitempty"`
	TimelineLimit   *int64           `json:"timeline_limit,omitempty"`
	IncludeOldRooms *IncludeOldRooms `json:"include_old_rooms,omitempty"`
}

// Response is the top-level sliding sync response as defined by MSC4186.
type Response struct {
	Pos        string                  `json:"pos"`
	TxnID      string                  `json:"txn_id,omitempty"`
	Lists      map[string]ResponseList `json:"lists,omitempty"`
	Rooms      map[string]RoomResponse `json:"rooms,omitempty"`
	Extensions ResponseExtensions      `json:"extensions,omitempty"`
}

// ResponseList contains the room count and sliding window operations for a list.
type ResponseList struct {
	Count int         `json:"count"`
	Ops   []SlidingOp `json:"ops,omitempty"`
}

// SlidingOp represents a single sliding window operation in a response list.
type SlidingOp struct {
	Op      string   `json:"op"`
	Range   [2]int64 `json:"range,omitempty"`
	RoomIDs []string `json:"room_ids,omitempty"`
	Index   *int64   `json:"index,omitempty"`   // used for INSERT and DELETE operations
	RoomID  string   `json:"room_id,omitempty"` // used for INSERT operations
}

// Sliding window operation type constants.
const (
	SlidingOpSync       = "SYNC"
	SlidingOpInvalidate = "INVALIDATE"
	SlidingOpDelete     = "DELETE"
	SlidingOpInsert     = "INSERT"
)

// RoomResponse contains all data for a single room included in a sliding sync response.
type RoomResponse struct {
	Name              string            `json:"name,omitempty"`
	RequiredState     []json.RawMessage `json:"required_state,omitempty"`
	Timeline          []json.RawMessage `json:"timeline,omitempty"`
	NotificationCount *int64            `json:"notification_count,omitempty"`
	HighlightCount    *int64            `json:"highlight_count,omitempty"`
	Initial           *bool             `json:"initial,omitempty"`
	IsDM              *bool             `json:"is_dm,omitempty"`
	JoinedCount       *int              `json:"joined_count,omitempty"`
	InvitedCount      *int              `json:"invited_count,omitempty"`
	PrevBatch         string            `json:"prev_batch,omitempty"`
	NumLive           *int              `json:"num_live,omitempty"`
	Timestamp         *int64            `json:"timestamp,omitempty"`
	Heroes            []Hero            `json:"heroes,omitempty"`
	BumpStamp         *int64            `json:"bump_stamp,omitempty"`
}

// Hero represents a summary of a room member used in room name computation.
type Hero struct {
	UserID string `json:"user_id"`
	Name   string `json:"displayname,omitempty"`
	Avatar string `json:"avatar_url,omitempty"`
}

// RequestExtensions contains all extension request configurations.
type RequestExtensions struct {
	E2EE        *E2EEExtensionRequest        `json:"e2ee,omitempty"`
	ToDevice    *ToDeviceExtensionRequest    `json:"to_device,omitempty"`
	AccountData *AccountDataExtensionRequest `json:"account_data,omitempty"`
	Typing      *TypingExtensionRequest      `json:"typing,omitempty"`
	Receipts    *ReceiptsExtensionRequest    `json:"receipts,omitempty"`
	Presence    *PresenceExtensionRequest    `json:"presence,omitempty"`
}

// ResponseExtensions contains all extension response data.
type ResponseExtensions struct {
	E2EE        *E2EEExtensionResponse        `json:"e2ee,omitempty"`
	ToDevice    *ToDeviceExtensionResponse    `json:"to_device,omitempty"`
	AccountData *AccountDataExtensionResponse `json:"account_data,omitempty"`
	Typing      *TypingExtensionResponse      `json:"typing,omitempty"`
	Receipts    *ReceiptsExtensionResponse    `json:"receipts,omitempty"`
	Presence    *PresenceExtensionResponse    `json:"presence,omitempty"`
}

// E2EEExtensionRequest configures the end-to-end encryption extension.
type E2EEExtensionRequest struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// E2EEExtensionResponse contains the end-to-end encryption extension response data.
type E2EEExtensionResponse struct {
	DeviceLists                  *DeviceLists   `json:"device_lists,omitempty"`
	DeviceOneTimeKeysCount       map[string]int `json:"device_one_time_keys_count,omitempty"`
	DeviceUnusedFallbackKeyTypes []string       `json:"device_unused_fallback_key_types,omitempty"`
}

// DeviceLists contains the device tracking lists returned by the E2EE extension.
type DeviceLists struct {
	Changed []string `json:"changed,omitempty"`
	Left    []string `json:"left,omitempty"`
}

// ToDeviceExtensionRequest configures the to-device message extension.
type ToDeviceExtensionRequest struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Since   string `json:"since,omitempty"`
	Limit   *int   `json:"limit,omitempty"`
}

// ToDeviceExtensionResponse contains to-device messages for the client.
type ToDeviceExtensionResponse struct {
	NextBatch string            `json:"next_batch,omitempty"`
	Events    []json.RawMessage `json:"events,omitempty"`
}

// AccountDataExtensionRequest configures the account data extension.
type AccountDataExtensionRequest struct {
	Enabled *bool    `json:"enabled,omitempty"`
	Lists   []string `json:"lists,omitempty"`
	Rooms   []string `json:"rooms,omitempty"`
}

// AccountDataExtensionResponse contains account data for the client.
type AccountDataExtensionResponse struct {
	Global []json.RawMessage            `json:"global,omitempty"`
	Rooms  map[string][]json.RawMessage `json:"rooms,omitempty"`
}

// TypingExtensionRequest configures the typing notification extension.
type TypingExtensionRequest struct {
	Enabled *bool    `json:"enabled,omitempty"`
	Lists   []string `json:"lists,omitempty"`
	Rooms   []string `json:"rooms,omitempty"`
}

// TypingExtensionResponse contains typing notification data keyed by room ID.
type TypingExtensionResponse struct {
	Rooms map[string]json.RawMessage `json:"rooms,omitempty"`
}

// ReceiptsExtensionRequest configures the read receipts extension.
type ReceiptsExtensionRequest struct {
	Enabled *bool    `json:"enabled,omitempty"`
	Lists   []string `json:"lists,omitempty"`
	Rooms   []string `json:"rooms,omitempty"`
}

// ReceiptsExtensionResponse contains read receipt data keyed by room ID.
type ReceiptsExtensionResponse struct {
	Rooms map[string]json.RawMessage `json:"rooms,omitempty"`
}

// PresenceExtensionRequest configures the presence extension.
type PresenceExtensionRequest struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// PresenceExtensionResponse contains presence events for the client.
type PresenceExtensionResponse struct {
	Events []json.RawMessage `json:"events,omitempty"`
}

// BoolPtr returns a pointer to the given bool value.
func BoolPtr(b bool) *bool { return &b }

// Int64Ptr returns a pointer to the given int64 value.
func Int64Ptr(n int64) *int64 { return &n }

// IntPtr returns a pointer to the given int value.
func IntPtr(n int) *int { return &n }
