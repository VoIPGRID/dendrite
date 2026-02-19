// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import (
	"sort"
	"strings"
)

// RoomMeta holds pre-fetched metadata about a room needed for filtering.
// All fields must be populated by the caller before passing to FilterRooms.
type RoomMeta struct {
	// RoomType is the value of m.room.create's type field.
	// nil means the room has no type (the default Matrix room type).
	RoomType *string

	// IsEncrypted is true when the room has an m.room.encryption state event.
	IsEncrypted bool

	// IsDM is true when the user's m.direct account data includes this room.
	IsDM bool

	// Membership is the user's current membership in this room
	// (e.g. "join", "invite", "leave", "ban", "knock").
	Membership string
}

// SortRoomsByRecency sorts room IDs by their most recent event, returning the
// sorted slice (most recent first).  latestPositions maps room_id to a
// monotonically increasing stream position; rooms without an entry sort last.
// sort.SliceStable is used so that rooms with equal positions retain their
// original relative order.
func SortRoomsByRecency(roomIDs []string, latestPositions map[string]int64) []string {
	sorted := make([]string, len(roomIDs))
	copy(sorted, roomIDs)

	sort.SliceStable(sorted, func(i, j int) bool {
		pi := latestPositions[sorted[i]]
		pj := latestPositions[sorted[j]]
		// Higher position == more recent; sort descending.
		return pi > pj
	})
	return sorted
}

// FilterRooms applies MSC4186 filters to a list of room IDs.
// roomMeta provides per-room metadata needed for filtering.
// When filters is nil no filtering is performed and all rooms are returned.
// The input order of roomIDs is preserved in the output.
func FilterRooms(roomIDs []string, filters *RequestFilters, roomMeta map[string]*RoomMeta) []string {
	if filters == nil {
		return roomIDs
	}

	// Pre-compute the "null room type" (nil *string) element sets for
	// room_types / not_room_types so we can do O(1) look-ups.
	var (
		wantTypes    map[string]bool // non-nil means the filter is active
		wantNullType bool            // filter allows rooms with no type
		bannedTypes  map[string]bool
		banNullType  bool
	)

	if len(filters.RoomTypes) > 0 {
		wantTypes = make(map[string]bool, len(filters.RoomTypes))
		for _, rt := range filters.RoomTypes {
			if rt == nil {
				wantNullType = true
			} else {
				wantTypes[*rt] = true
			}
		}
	}

	if len(filters.NotRoomTypes) > 0 {
		bannedTypes = make(map[string]bool, len(filters.NotRoomTypes))
		for _, rt := range filters.NotRoomTypes {
			if rt == nil {
				banNullType = true
			} else {
				bannedTypes[*rt] = true
			}
		}
	}

	out := roomIDs[:0:len(roomIDs)] // reuse backing array; zero length
	out = make([]string, 0, len(roomIDs))

	for _, id := range roomIDs {
		meta := roomMeta[id]
		if meta == nil {
			// Missing metadata: include the room unless we are actively
			// filtering on a property that requires metadata.
			// Conservative choice: skip rooms without metadata only when a
			// filter specifically targets that property.
			meta = &RoomMeta{}
		}

		// --- is_dm ---
		if filters.IsDM != nil {
			if *filters.IsDM != meta.IsDM {
				continue
			}
		}

		// --- is_encrypted ---
		if filters.IsEncrypted != nil {
			if *filters.IsEncrypted != meta.IsEncrypted {
				continue
			}
		}

		// --- is_invite ---
		if filters.IsInvite != nil {
			isInvite := strings.EqualFold(meta.Membership, "invite")
			if *filters.IsInvite != isInvite {
				continue
			}
		}

		// --- room_types (allowlist) ---
		if wantTypes != nil || wantNullType {
			roomTypeMatches := false
			if meta.RoomType == nil {
				roomTypeMatches = wantNullType
			} else {
				roomTypeMatches = wantTypes[*meta.RoomType]
			}
			if !roomTypeMatches {
				continue
			}
		}

		// --- not_room_types (denylist) ---
		if bannedTypes != nil || banNullType {
			if meta.RoomType == nil {
				if banNullType {
					continue
				}
			} else if bannedTypes[*meta.RoomType] {
				continue
			}
		}

		out = append(out, id)
	}
	return out
}

// ExtractRange extracts the room IDs within the sliding window range
// [start, end] inclusive (0-indexed).  The range is clamped to the length of
// the list.  Returns nil if the start index is out of bounds.
func ExtractRange(sortedRoomIDs []string, r [2]int64) []string {
	n := int64(len(sortedRoomIDs))
	if n == 0 {
		return nil
	}

	start := r[0]
	end := r[1]

	if start < 0 {
		start = 0
	}
	if start >= n {
		return nil
	}
	if end >= n {
		end = n - 1
	}
	if end < start {
		return nil
	}

	return sortedRoomIDs[start : end+1]
}
