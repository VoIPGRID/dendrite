// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

// GenerateListOps computes the sliding window operations needed to update a
// client's view of a room list.
//
// Parameters:
//   - prevRoomIDs: the room list as last sent to the client.
//     May be nil or empty on an initial sync.
//   - currRoomIDs: the current sorted and filtered room list.
//   - ranges: the client's requested visible windows; each element is
//     [start, end] inclusive and 0-indexed.
//   - isInitial: true when this is the first response for this list.
//
// Returns the list of SlidingOp operations to send to the client and the
// total count of rooms in the current list (for the response "count" field).
//
// Initial sync strategy: for each requested range emit a single SYNC op
// containing the room IDs inside that window.
//
// Incremental sync strategy:
//   - Emit SYNC ops for rooms that are now inside a range but were not
//     previously visible at that position.
//   - Emit INVALIDATE ops for index ranges that previously contained rooms
//     that are no longer visible at those positions.
func GenerateListOps(prevRoomIDs, currRoomIDs []string, ranges [][2]int64, isInitial bool) (ops []SlidingOp, count int) {
	count = len(currRoomIDs)

	if isInitial || len(prevRoomIDs) == 0 {
		// Initial sync: emit a SYNC op per requested range.
		for _, r := range ranges {
			slice := extractWindowSlice(currRoomIDs, r)
			if slice == nil {
				continue
			}
			ops = append(ops, SlidingOp{
				Op:      SlidingOpSync,
				Range:   r,
				RoomIDs: slice,
			})
		}
		return ops, count
	}

	// Incremental sync.
	//
	// Build a reverse index of currRoomIDs so we can answer
	// "what index is room X at now?" in O(1).
	currIdx := make(map[string]int64, len(currRoomIDs))
	for i, id := range currRoomIDs {
		currIdx[id] = int64(i)
	}

	// Build a reverse index for prevRoomIDs similarly.
	prevIdx := make(map[string]int64, len(prevRoomIDs))
	for i, id := range prevRoomIDs {
		prevIdx[id] = int64(i)
	}

	// Track which indices in the current list need a SYNC op and which
	// positions in the previous list need an INVALIDATE op.
	//
	// We collect contiguous runs of indices so we can emit range-based ops
	// rather than one op per room.

	// syncIndices: current-list indices that need to be (re-)sent.
	syncIndices := make(map[int64]string, 16)
	// invalidateIndices: previous-list indices that are now stale.
	invalidateIndices := make(map[int64]bool, 16)

	// For every position in the current list that falls inside a requested
	// range, check whether the room at that position was already sent to the
	// client at the same position.
	for i, id := range currRoomIDs {
		idx := int64(i)
		if !isInRanges(idx, ranges) {
			continue
		}
		// The client should see this room at index i.
		prevPos, wasPrev := prevIdx[id]
		if !wasPrev {
			// Brand new room — must SYNC.
			syncIndices[idx] = id
			continue
		}
		if prevPos != idx {
			// Room moved — must SYNC at new position.
			syncIndices[idx] = id
		}
		// If prevPos == idx the client already has it in the right place;
		// no action needed.
	}

	// For every position in the previous list that fell inside a range,
	// check whether the same room is still there.  If not, we may need to
	// INVALIDATE that range segment.
	for i, id := range prevRoomIDs {
		idx := int64(i)
		if !isInRanges(idx, ranges) {
			continue
		}
		// The client had room id at index i.
		currPos, isCurr := currIdx[id]
		if !isCurr {
			// Room no longer in the list at all — position is now stale.
			invalidateIndices[idx] = true
			continue
		}
		if currPos != idx {
			// Room moved away from this position — position is stale unless
			// the new room at idx is covered by a SYNC op.
			if _, syncing := syncIndices[idx]; !syncing {
				invalidateIndices[idx] = true
			}
		}
	}

	// Emit INVALIDATE ops for contiguous runs within each requested range.
	for _, r := range ranges {
		runStart := int64(-1)
		flush := func(runEnd int64) {
			if runStart < 0 {
				return
			}
			ops = append(ops, SlidingOp{
				Op:    SlidingOpInvalidate,
				Range: [2]int64{runStart, runEnd},
			})
			runStart = -1
		}

		for idx := r[0]; idx <= r[1]; idx++ {
			if invalidateIndices[idx] {
				if runStart < 0 {
					runStart = idx
				}
			} else {
				flush(idx - 1)
			}
		}
		flush(r[1])
	}

	// Emit SYNC ops for contiguous runs within each requested range.
	for _, r := range ranges {
		var runStart int64 = -1
		var runRooms []string

		flush := func(runEnd int64) {
			if runStart < 0 || len(runRooms) == 0 {
				return
			}
			ops = append(ops, SlidingOp{
				Op:      SlidingOpSync,
				Range:   [2]int64{runStart, runEnd},
				RoomIDs: runRooms,
			})
			runStart = -1
			runRooms = nil
		}

		for idx := r[0]; idx <= r[1]; idx++ {
			if id, ok := syncIndices[idx]; ok {
				if runStart < 0 {
					runStart = idx
				}
				runRooms = append(runRooms, id)
			} else {
				flush(idx - 1)
			}
		}
		flush(r[1])
	}

	return ops, count
}

// extractWindowSlice returns the sub-slice of roomIDs that falls within the
// range [r[0], r[1]] inclusive.  Returns nil if the range is entirely out of
// bounds.
func extractWindowSlice(roomIDs []string, r [2]int64) []string {
	n := int64(len(roomIDs))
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
	// Return a copy so callers cannot mutate the original slice.
	out := make([]string, end-start+1)
	copy(out, roomIDs[start:end+1])
	return out
}

// isInRanges reports whether idx falls within any of the given [start, end]
// inclusive ranges.
func isInRanges(idx int64, ranges [][2]int64) bool {
	for _, r := range ranges {
		if idx >= r[0] && idx <= r[1] {
			return true
		}
	}
	return false
}
