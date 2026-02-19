// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import "encoding/json"

// RoomData contains pre-fetched data for a single room that is ready to be
// assembled into a wire-format RoomResponse.
type RoomData struct {
	// Name is the computed display name for the room.
	Name string

	// RequiredState holds the raw JSON of the state events requested by the
	// client's required_state filter.
	RequiredState []json.RawMessage

	// Timeline holds the raw JSON of the timeline events to include.
	Timeline []json.RawMessage

	// NotificationCount is the unread notification count for this room.
	NotificationCount int64

	// HighlightCount is the unread highlight count for this room.
	HighlightCount int64

	// Initial is true when this is the first time the room is being sent to
	// the client for the current connection.
	Initial bool

	// JoinedCount is the number of joined members.
	JoinedCount int

	// InvitedCount is the number of invited members.
	InvitedCount int

	// PrevBatch is the pagination token for fetching earlier events.
	PrevBatch string

	// NumLive is the number of live (non-historical) timeline events.
	NumLive int

	// Timestamp is the origin_server_ts of the most recent event in ms.
	Timestamp int64

	// Heroes are the room member heroes for display name / avatar computation.
	Heroes []Hero

	// BumpStamp is the stream position of the most recent "bump" event.
	BumpStamp int64

	// IsDM is true if this room is a direct message room for the user.
	IsDM bool
}

// MergeSubscription merges a list-level subscription config and a per-room
// subscription config into a single effective subscription.
//
// Per MSC4186 semantics:
//   - timeline_limit is the maximum of both values (nil counts as 0).
//   - required_state is the union of both slices (duplicates are preserved;
//     the spec does not require deduplication).
//
// Either argument may be nil, in which case the other is returned as-is
// (wrapped in a value copy).
func MergeSubscription(listSub, roomSub *RoomSubscription) RoomSubscription {
	var merged RoomSubscription

	// Collect timeline_limit values.
	var listLimit, roomLimit int64
	if listSub != nil && listSub.TimelineLimit != nil {
		listLimit = *listSub.TimelineLimit
	}
	if roomSub != nil && roomSub.TimelineLimit != nil {
		roomLimit = *roomSub.TimelineLimit
	}
	maxLimit := max(listLimit, roomLimit)
	merged.TimelineLimit = Int64Ptr(maxLimit)

	// Union of required_state entries.
	var reqState [][2]string
	if listSub != nil {
		reqState = append(reqState, listSub.RequiredState...)
	}
	if roomSub != nil {
		reqState = append(reqState, roomSub.RequiredState...)
	}
	merged.RequiredState = reqState

	return merged
}

// BuildRoomResponse converts a RoomData into the wire-format RoomResponse that
// is sent to the client.  When isInitial is true the initial flag is set in the
// response.
func BuildRoomResponse(data *RoomData, isInitial bool) RoomResponse {
	resp := RoomResponse{}

	if data.Name != "" {
		resp.Name = data.Name
	}
	if len(data.RequiredState) > 0 {
		resp.RequiredState = data.RequiredState
	}
	if len(data.Timeline) > 0 {
		resp.Timeline = data.Timeline
	}

	resp.NotificationCount = Int64Ptr(data.NotificationCount)
	resp.HighlightCount = Int64Ptr(data.HighlightCount)

	if isInitial {
		resp.Initial = BoolPtr(true)
	}

	if data.JoinedCount > 0 {
		resp.JoinedCount = IntPtr(data.JoinedCount)
	}
	if data.InvitedCount > 0 {
		resp.InvitedCount = IntPtr(data.InvitedCount)
	}
	if data.PrevBatch != "" {
		resp.PrevBatch = data.PrevBatch
	}
	if data.NumLive > 0 {
		resp.NumLive = IntPtr(data.NumLive)
	}
	if data.Timestamp > 0 {
		resp.Timestamp = Int64Ptr(data.Timestamp)
	}
	if len(data.Heroes) > 0 {
		resp.Heroes = data.Heroes
	}
	if data.BumpStamp > 0 {
		resp.BumpStamp = Int64Ptr(data.BumpStamp)
	}

	return resp
}
