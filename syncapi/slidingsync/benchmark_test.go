// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/element-hq/dendrite/setup/config"
	"github.com/element-hq/dendrite/syncapi/slidingsync"
)

// generateRoomIDs returns n room IDs of the form "!roomN:example.com".
func generateRoomIDs(n int) []string {
	rooms := make([]string, n)
	for i := range rooms {
		rooms[i] = fmt.Sprintf("!room%d:example.com", i)
	}
	return rooms
}

// generatePositions returns a positions map where room at index i receives
// position (n - i), giving descending order (most recent first).
func generatePositions(roomIDs []string) map[string]int64 {
	positions := make(map[string]int64, len(roomIDs))
	for i, id := range roomIDs {
		positions[id] = int64(len(roomIDs) - i)
	}
	return positions
}

// generateRoomMeta returns a RoomMeta map with deterministic IsDM /
// IsEncrypted flags so that filter benchmarks have meaningful work to do.
func generateRoomMeta(roomIDs []string) map[string]*slidingsync.RoomMeta {
	meta := make(map[string]*slidingsync.RoomMeta, len(roomIDs))
	for i, id := range roomIDs {
		meta[id] = &slidingsync.RoomMeta{
			IsDM:        i%3 == 0,
			IsEncrypted: i%2 == 0,
			Membership:  "join",
		}
	}
	return meta
}

// BenchmarkGenerateListOpsInitial100 measures GenerateListOps for an initial
// sync over a 100-room list with a [0,19] window.
func BenchmarkGenerateListOpsInitial100(b *testing.B) {
	rooms := generateRoomIDs(100)
	ranges := [][2]int64{{0, 19}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slidingsync.GenerateListOps(nil, rooms, ranges, true)
	}
}

// BenchmarkGenerateListOpsInitial1000 measures GenerateListOps for an initial
// sync over a 1000-room list with a [0,19] window.
func BenchmarkGenerateListOpsInitial1000(b *testing.B) {
	rooms := generateRoomIDs(1000)
	ranges := [][2]int64{{0, 19}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slidingsync.GenerateListOps(nil, rooms, ranges, true)
	}
}

// BenchmarkGenerateListOpsIncremental1000 measures GenerateListOps for an
// incremental sync with 1 room that moved to the front of a 1000-room list.
func BenchmarkGenerateListOpsIncremental1000(b *testing.B) {
	n := 1000
	prev := generateRoomIDs(n)

	// Simulate 1 room moving from position 500 to position 0 (most recent).
	curr := make([]string, n)
	copy(curr, prev)
	// Move room 500 to the front.
	moved := curr[500]
	copy(curr[1:], curr[:500])
	curr[0] = moved

	ranges := [][2]int64{{0, 19}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slidingsync.GenerateListOps(prev, curr, ranges, false)
	}
}

// BenchmarkSortRoomsByRecency100 measures SortRoomsByRecency over 100 rooms.
func BenchmarkSortRoomsByRecency100(b *testing.B) {
	rooms := generateRoomIDs(100)
	positions := generatePositions(rooms)
	// Shuffle so the sort has real work to do.
	shuffled := make([]string, len(rooms))
	for i, j := 0, len(rooms)-1; i <= j; i, j = i+1, j-1 {
		shuffled[i] = rooms[j]
		shuffled[j] = rooms[i]
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slidingsync.SortRoomsByRecency(shuffled, positions)
	}
}

// BenchmarkSortRoomsByRecency1000 measures SortRoomsByRecency over 1000 rooms.
func BenchmarkSortRoomsByRecency1000(b *testing.B) {
	rooms := generateRoomIDs(1000)
	positions := generatePositions(rooms)
	// Reverse so we always start with the worst-case ordering.
	shuffled := make([]string, len(rooms))
	for i, j := 0, len(rooms)-1; i <= j; i, j = i+1, j-1 {
		shuffled[i] = rooms[j]
		shuffled[j] = rooms[i]
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slidingsync.SortRoomsByRecency(shuffled, positions)
	}
}

// BenchmarkFilterRooms1000 measures FilterRooms with an IsDM filter over
// 1000 rooms. Approximately one-third of rooms match IsDM == true.
func BenchmarkFilterRooms1000(b *testing.B) {
	rooms := generateRoomIDs(1000)
	meta := generateRoomMeta(rooms)
	isDM := true
	filters := &slidingsync.RequestFilters{IsDM: &isDM}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slidingsync.FilterRooms(rooms, filters, meta)
	}
}

// BenchmarkExtractRange measures ExtractRange over a 1000-room list with a
// [0,19] window.
func BenchmarkExtractRange(b *testing.B) {
	rooms := generateRoomIDs(1000)
	r := [2]int64{0, 19}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slidingsync.ExtractRange(rooms, r)
	}
}

// BenchmarkComputeRoomDeltas100 measures ComputeRoomDeltas with 100 changed
// rooms against a fresh ConnState (all rooms are new from the client's view).
func BenchmarkComputeRoomDeltas100(b *testing.B) {
	conn := slidingsync.NewConnState("@alice:example.com", "DEVICE", "conn")
	changed := generateRoomIDs(100)
	const currentPDUPos int64 = 1000
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slidingsync.ComputeRoomDeltas(conn, changed, currentPDUPos)
	}
}

// BenchmarkConnStateSnapshot measures Snapshot serialisation with 100 list
// entries and 500 sent rooms in the connection state.
func BenchmarkConnStateSnapshot(b *testing.B) {
	conn := slidingsync.NewConnState("@alice:example.com", "DEVICE", "conn")

	// Populate 100 list subscriptions.
	for i := range 100 {
		name := fmt.Sprintf("list%d", i)
		conn.Lists[name] = slidingsync.RequestList{
			Ranges: [][2]int64{{0, 19}},
		}
	}

	// Mark 500 rooms as sent.
	for i := range 500 {
		conn.MarkRoomSent(fmt.Sprintf("!room%d:example.com", i), int64(i+1))
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := conn.Snapshot(); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkConnStateRestore measures RestoreConnState deserialisation from a
// snapshot that contains 100 lists and 500 sent rooms.
func BenchmarkConnStateRestore(b *testing.B) {
	// Build a snapshot to restore from.
	conn := slidingsync.NewConnState("@alice:example.com", "DEVICE", "conn")
	conn.NextPos()
	for i := range 100 {
		conn.Lists[fmt.Sprintf("list%d", i)] = slidingsync.RequestList{Ranges: [][2]int64{{0, 19}}}
	}
	for i := range 500 {
		conn.MarkRoomSent(fmt.Sprintf("!room%d:example.com", i), int64(i+1))
	}
	stateJSON, err := conn.Snapshot()
	if err != nil {
		b.Fatalf("Snapshot: %v", err)
	}
	pos := conn.Pos()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := slidingsync.RestoreConnState("@alice:example.com", "DEVICE", "conn", pos, stateJSON); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkProcessRequestMerge measures ConnState.ProcessRequest with a
// request that carries 5 list subscriptions and 10 room subscriptions.
func BenchmarkProcessRequestMerge(b *testing.B) {
	conn := slidingsync.NewConnState("@alice:example.com", "DEVICE", "conn")

	req := &slidingsync.Request{
		ConnID: "conn",
		Lists:  make(map[string]slidingsync.RequestList, 5),
		RoomSubscriptions: make(map[string]slidingsync.RoomSubscription, 10),
	}
	for i := range 5 {
		req.Lists[fmt.Sprintf("list%d", i)] = slidingsync.RequestList{
			Ranges: [][2]int64{{0, 19}},
		}
	}
	for i := range 10 {
		req.RoomSubscriptions[fmt.Sprintf("!room%d:example.com", i)] = slidingsync.RoomSubscription{}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		conn.ProcessRequest(req)
	}
}

// BenchmarkHandlerInitialSync measures the full handler round-trip for an
// initial sync with a [0,19] window over an empty room list (MVP handler).
func BenchmarkHandlerInitialSync(b *testing.B) {
	db := &handlerStubDB{connections: make(map[string]handlerStubConn)}
	cfg := &config.SlidingSync{
		Enabled:        true,
		ConnectionTTL:  30 * time.Minute,
		MaxConnections: 10000,
	}
	connMgr := slidingsync.NewConnManager(db, cfg)
	handler := slidingsync.NewHandler(connMgr, cfg)
	device := testDevice()

	const body = `{"lists":{"all":{"ranges":[[0,19]]}}}`

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := makeRequest(b, body)
		_ = handler.OnSlidingSync(req, device)
	}
}
