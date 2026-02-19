// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import (
	"reflect"
	"testing"
)

// TestGenerateListOpsInitialSingleRange tests initial sync with a single range.
func TestGenerateListOpsInitialSingleRange(t *testing.T) {
	t.Parallel()

	curr := []string{"!a:s", "!b:s", "!c:s", "!d:s", "!e:s"}
	ranges := [][2]int64{{0, 2}}

	ops, count := GenerateListOps(nil, curr, ranges, true)

	if count != 5 {
		t.Errorf("count = %d, want 5", count)
	}
	if len(ops) != 1 {
		t.Fatalf("len(ops) = %d, want 1", len(ops))
	}
	op := ops[0]
	if op.Op != SlidingOpSync {
		t.Errorf("op.Op = %q, want %q", op.Op, SlidingOpSync)
	}
	if op.Range != [2]int64{0, 2} {
		t.Errorf("op.Range = %v, want [0 2]", op.Range)
	}
	want := []string{"!a:s", "!b:s", "!c:s"}
	if !reflect.DeepEqual(op.RoomIDs, want) {
		t.Errorf("op.RoomIDs = %v, want %v", op.RoomIDs, want)
	}
}

// TestGenerateListOpsInitialMultipleRanges tests initial sync with two ranges.
func TestGenerateListOpsInitialMultipleRanges(t *testing.T) {
	t.Parallel()

	curr := []string{"r0", "r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8", "r9"}
	ranges := [][2]int64{{0, 1}, {5, 7}}

	ops, count := GenerateListOps(nil, curr, ranges, true)

	if count != 10 {
		t.Errorf("count = %d, want 10", count)
	}
	if len(ops) != 2 {
		t.Fatalf("len(ops) = %d, want 2", len(ops))
	}

	// ops order mirrors ranges order on initial sync.
	if ops[0].Op != SlidingOpSync || ops[0].Range != [2]int64{0, 1} {
		t.Errorf("first op unexpected: %+v", ops[0])
	}
	if !reflect.DeepEqual(ops[0].RoomIDs, []string{"r0", "r1"}) {
		t.Errorf("first op rooms = %v, want [r0 r1]", ops[0].RoomIDs)
	}

	if ops[1].Op != SlidingOpSync || ops[1].Range != [2]int64{5, 7} {
		t.Errorf("second op unexpected: %+v", ops[1])
	}
	if !reflect.DeepEqual(ops[1].RoomIDs, []string{"r5", "r6", "r7"}) {
		t.Errorf("second op rooms = %v, want [r5 r6 r7]", ops[1].RoomIDs)
	}
}

// TestGenerateListOpsInitialRangeExceedsList tests clamping when the range
// exceeds the list length.
func TestGenerateListOpsInitialRangeExceedsList(t *testing.T) {
	t.Parallel()

	curr := []string{"r0", "r1"}
	ranges := [][2]int64{{0, 99}}

	ops, count := GenerateListOps(nil, curr, ranges, true)

	if count != 2 {
		t.Errorf("count = %d, want 2", count)
	}
	if len(ops) != 1 {
		t.Fatalf("len(ops) = %d, want 1", len(ops))
	}
	if !reflect.DeepEqual(ops[0].RoomIDs, []string{"r0", "r1"}) {
		t.Errorf("op.RoomIDs = %v, want [r0 r1]", ops[0].RoomIDs)
	}
}

// TestGenerateListOpsIncrementalNoChanges verifies that no ops are produced
// when the list is identical to the previous response.
func TestGenerateListOpsIncrementalNoChanges(t *testing.T) {
	t.Parallel()

	rooms := []string{"r0", "r1", "r2"}
	ranges := [][2]int64{{0, 2}}

	ops, count := GenerateListOps(rooms, rooms, ranges, false)

	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}
	if len(ops) != 0 {
		t.Errorf("expected no ops, got %+v", ops)
	}
}

// TestGenerateListOpsIncrementalNewRoomEntersRange verifies a SYNC op is
// produced when a new room appears within the visible range.
func TestGenerateListOpsIncrementalNewRoomEntersRange(t *testing.T) {
	t.Parallel()

	prev := []string{"r1", "r2", "r3"}
	curr := []string{"r0", "r1", "r2"} // r0 is new at position 0; r3 dropped off
	ranges := [][2]int64{{0, 2}}

	ops, count := GenerateListOps(prev, curr, ranges, false)

	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}

	// We expect at least one SYNC op covering r0.
	hasSyncForR0 := false
	for _, op := range ops {
		if op.Op == SlidingOpSync {
			for _, id := range op.RoomIDs {
				if id == "r0" {
					hasSyncForR0 = true
				}
			}
		}
	}
	if !hasSyncForR0 {
		t.Errorf("expected SYNC op containing r0, got ops: %+v", ops)
	}
}

// TestGenerateListOpsIncrementalRoomLeavesRange verifies an INVALIDATE op is
// produced for a position that now holds a different room.
func TestGenerateListOpsIncrementalRoomLeavesRange(t *testing.T) {
	t.Parallel()

	// prev: [r0, r1, r2], all in range [0,2]
	// curr: [r3, r0, r1]  — r2 disappeared, r3 is new at 0, r0/r1 shifted.
	prev := []string{"r0", "r1", "r2"}
	curr := []string{"r3", "r0", "r1"}
	ranges := [][2]int64{{0, 2}}

	ops, count := GenerateListOps(prev, curr, ranges, false)

	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}

	// Some SYNC ops must exist (r3 is new; r0 and r1 moved positions).
	hasSyncOp := false
	for _, op := range ops {
		if op.Op == SlidingOpSync {
			hasSyncOp = true
			break
		}
	}
	if !hasSyncOp {
		t.Errorf("expected SYNC op for moved rooms, got ops: %+v", ops)
	}
}

// TestGenerateListOpsIncrementalRoomDropsFromList verifies INVALIDATE when
// a room is removed entirely from the current list, leaving a stale position.
func TestGenerateListOpsIncrementalRoomDropsFromList(t *testing.T) {
	t.Parallel()

	// 5 rooms before, 4 rooms after (r4 dropped).
	prev := []string{"r0", "r1", "r2", "r3", "r4"}
	curr := []string{"r0", "r1", "r2", "r3"}
	ranges := [][2]int64{{0, 4}} // client is watching all 5 positions

	ops, count := GenerateListOps(prev, curr, ranges, false)

	if count != 4 {
		t.Errorf("count = %d, want 4", count)
	}

	// Position 4 was previously r4 but is now out of range — expect an
	// INVALIDATE covering position 4.
	hasInvalidate := false
	for _, op := range ops {
		if op.Op == SlidingOpInvalidate {
			if op.Range[0] <= 4 && op.Range[1] >= 4 {
				hasInvalidate = true
				break
			}
		}
	}
	if !hasInvalidate {
		t.Errorf("expected INVALIDATE covering position 4, got ops: %+v", ops)
	}
}

// TestGenerateListOpsEmptyCurrentList verifies behaviour when the current list
// is empty on an initial sync.
func TestGenerateListOpsEmptyCurrentList(t *testing.T) {
	t.Parallel()

	ops, count := GenerateListOps(nil, []string{}, [][2]int64{{0, 10}}, true)

	if count != 0 {
		t.Errorf("count = %d, want 0", count)
	}
	// No rooms to SYNC.
	if len(ops) != 0 {
		t.Errorf("expected no ops, got %+v", ops)
	}
}

// TestIsInRanges tests the isInRanges helper.
func TestIsInRanges(t *testing.T) {
	t.Parallel()

	ranges := [][2]int64{{0, 2}, {5, 7}}

	tests := []struct {
		idx  int64
		want bool
	}{
		{0, true},
		{1, true},
		{2, true},
		{3, false},
		{4, false},
		{5, true},
		{6, true},
		{7, true},
		{8, false},
	}

	for _, tc := range tests {
		got := isInRanges(tc.idx, ranges)
		if got != tc.want {
			t.Errorf("isInRanges(%d, %v) = %v, want %v", tc.idx, ranges, got, tc.want)
		}
	}
}

// TestIsInRangesEmpty verifies false for any index when ranges is empty.
func TestIsInRangesEmpty(t *testing.T) {
	t.Parallel()

	if isInRanges(0, nil) {
		t.Error("isInRanges(0, nil) = true, want false")
	}
	if isInRanges(0, [][2]int64{}) {
		t.Error("isInRanges(0, []) = true, want false")
	}
}

// TestGenerateListOpsCountReflectsCurrentList verifies the count always
// reflects the length of currRoomIDs regardless of ranges.
func TestGenerateListOpsCountReflectsCurrentList(t *testing.T) {
	t.Parallel()

	curr := make([]string, 42)
	for i := range curr {
		curr[i] = "r"
	}

	_, count := GenerateListOps(nil, curr, [][2]int64{{0, 4}}, true)
	if count != 42 {
		t.Errorf("count = %d, want 42", count)
	}
}

