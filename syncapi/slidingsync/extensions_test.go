// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/element-hq/dendrite/syncapi/slidingsync"
)

// ---------------------------------------------------------------------------
// Mock implementations
// ---------------------------------------------------------------------------

// mockTypingProvider is a stub TypingProvider for tests.
type mockTypingProvider struct {
	// data maps roomID to typing users list.
	data map[string][]string
	// updatedAfter maps roomID to the position from which it is considered updated.
	updatedAfter map[string]int64
}

func (m *mockTypingProvider) GetTypingUsersIfUpdatedAfter(roomID string, position int64) (users []string, updated bool) {
	threshold, ok := m.updatedAfter[roomID]
	if !ok {
		return nil, false
	}
	// The room is considered updated when the caller's last-seen position is
	// strictly less than the threshold position at which the room last changed.
	// A threshold of 1 means "changed at pos 1, so callers at pos 0 see it".
	if position < threshold {
		return m.data[roomID], true
	}
	return nil, false
}

// mockReceiptProvider is a stub ReceiptProvider for tests.
type mockReceiptProvider struct {
	receipts []slidingsync.ReceiptEvent
	lastPos  int64
	err      error
}

func (m *mockReceiptProvider) RoomReceiptsAfter(_ context.Context, _ []string, _ int64) (int64, []slidingsync.ReceiptEvent, error) {
	return m.lastPos, m.receipts, m.err
}

// mockAccountDataProvider is a stub AccountDataProvider for tests.
type mockAccountDataProvider struct {
	dataTypes map[string][]string            // roomID -> type names
	content   map[string]map[string][]byte  // roomID -> type -> raw JSON
	newPos    int64
	rangeErr  error
	queryErr  error
}

func (m *mockAccountDataProvider) GetAccountDataInRange(_ context.Context, _ string, _, _ int64) (map[string][]string, int64, error) {
	return m.dataTypes, m.newPos, m.rangeErr
}

func (m *mockAccountDataProvider) QueryAccountData(_ context.Context, _, roomID, dataType string) (json.RawMessage, error) {
	if m.queryErr != nil {
		return nil, m.queryErr
	}
	if room, ok := m.content[roomID]; ok {
		if data, ok := room[dataType]; ok {
			return json.RawMessage(data), nil
		}
	}
	return nil, nil
}

// mockSendToDeviceProvider is a stub SendToDeviceProvider for tests.
type mockSendToDeviceProvider struct {
	msgs   []slidingsync.SendToDeviceMsg
	newPos int64
	err    error
}

func (m *mockSendToDeviceProvider) SendToDeviceUpdatesForSync(_ context.Context, _, _ string, _, _ int64) (int64, []slidingsync.SendToDeviceMsg, error) {
	return m.newPos, m.msgs, m.err
}

// mockDeviceListProvider is a stub DeviceListProvider for tests.
type mockDeviceListProvider struct {
	changedUsers  []string
	latestOffset  int64
	keyChangesErr error
	otkCounts     map[string]int
	otkErr        error
	fallbackAlgos []string
	fallbackErr   error
}

func (m *mockDeviceListProvider) QueryKeyChanges(_ context.Context, _, _ int64) ([]string, int64, error) {
	return m.changedUsers, m.latestOffset, m.keyChangesErr
}

func (m *mockDeviceListProvider) QueryOneTimeKeysCount(_ context.Context, _, _ string) (map[string]int, error) {
	return m.otkCounts, m.otkErr
}

func (m *mockDeviceListProvider) QueryUnusedFallbackKeyAlgorithms(_ context.Context, _, _ string) ([]string, error) {
	return m.fallbackAlgos, m.fallbackErr
}

// mockPresenceProvider is a stub PresenceProvider for tests.
type mockPresenceProvider struct {
	presences []slidingsync.PresenceEvent
	err       error
}

func (m *mockPresenceProvider) PresenceAfter(_ context.Context, _ int64) ([]slidingsync.PresenceEvent, error) {
	return m.presences, m.err
}

// ---------------------------------------------------------------------------
// Helper builders
// ---------------------------------------------------------------------------

func newConn() *slidingsync.ConnState {
	return slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")
}

func allEnabledReq() *slidingsync.RequestExtensions {
	return &slidingsync.RequestExtensions{
		E2EE:        &slidingsync.E2EEExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
		ToDevice:    &slidingsync.ToDeviceExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
		AccountData: &slidingsync.AccountDataExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
		Typing:      &slidingsync.TypingExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
		Receipts:    &slidingsync.ReceiptsExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
		Presence:    &slidingsync.PresenceExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
}

// ---------------------------------------------------------------------------
// Basic nil / disabled tests
// ---------------------------------------------------------------------------

func TestProcessExtensionsNilRequest(t *testing.T) {
	t.Parallel()
	resp := slidingsync.ProcessExtensions(context.Background(), nil, newConn(), &slidingsync.ExtensionDeps{}, nil, false)
	if resp != nil {
		t.Errorf("expected nil response for nil request, got %+v", resp)
	}
}

func TestProcessExtensionsAllDisabled(t *testing.T) {
	t.Parallel()
	f := slidingsync.BoolPtr(false)
	req := &slidingsync.RequestExtensions{
		E2EE:        &slidingsync.E2EEExtensionRequest{Enabled: f},
		ToDevice:    &slidingsync.ToDeviceExtensionRequest{Enabled: f},
		AccountData: &slidingsync.AccountDataExtensionRequest{Enabled: f},
		Typing:      &slidingsync.TypingExtensionRequest{Enabled: f},
		Receipts:    &slidingsync.ReceiptsExtensionRequest{Enabled: f},
		Presence:    &slidingsync.PresenceExtensionRequest{Enabled: f},
	}
	resp := slidingsync.ProcessExtensions(context.Background(), req, newConn(), &slidingsync.ExtensionDeps{}, nil, false)
	if resp != nil {
		t.Errorf("expected nil response when all extensions disabled, got %+v", resp)
	}
}

func TestProcessExtensionsNilDeps(t *testing.T) {
	t.Parallel()
	req := allEnabledReq()
	// Should not panic; deps == nil means return nil.
	resp := slidingsync.ProcessExtensions(context.Background(), req, newConn(), nil, nil, false)
	if resp != nil {
		t.Errorf("expected nil response for nil deps, got %+v", resp)
	}
}

// ---------------------------------------------------------------------------
// Typing extension tests
// ---------------------------------------------------------------------------

func TestProcessTypingBasic(t *testing.T) {
	t.Parallel()
	provider := &mockTypingProvider{
		data:         map[string][]string{"!room1:example.com": {"@alice:example.com", "@bob:example.com"}},
		updatedAfter: map[string]int64{"!room1:example.com": 1}, // changed at pos 1; visible to callers at pos 0
	}
	deps := &slidingsync.ExtensionDeps{Typing: provider}
	req := &slidingsync.RequestExtensions{
		Typing: &slidingsync.TypingExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!room1:example.com"}, false)
	if resp == nil || resp.Typing == nil {
		t.Fatal("expected non-nil typing response")
	}
	raw, ok := resp.Typing.Rooms["!room1:example.com"]
	if !ok {
		t.Fatal("expected !room1:example.com in typing rooms")
	}
	var parsed map[string][]string
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("failed to unmarshal typing content: %v", err)
	}
	if len(parsed["user_ids"]) != 2 {
		t.Errorf("expected 2 typing users, got %d", len(parsed["user_ids"]))
	}
}

func TestProcessTypingNoUpdates(t *testing.T) {
	t.Parallel()
	provider := &mockTypingProvider{
		data:         map[string][]string{},
		updatedAfter: map[string]int64{}, // nothing updated
	}
	deps := &slidingsync.ExtensionDeps{Typing: provider}
	req := &slidingsync.RequestExtensions{
		Typing: &slidingsync.TypingExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!room1:example.com"}, false)
	if resp != nil {
		t.Errorf("expected nil response when no typing updates, got %+v", resp)
	}
}

func TestProcessTypingFiltersBySubscribedRooms(t *testing.T) {
	t.Parallel()
	provider := &mockTypingProvider{
		data: map[string][]string{
			"!room1:example.com": {"@alice:example.com"},
			"!room2:example.com": {"@bob:example.com"},
		},
		updatedAfter: map[string]int64{
			"!room1:example.com": 1, // changed at pos 1; visible to callers at pos 0
			"!room2:example.com": 1,
		},
	}
	deps := &slidingsync.ExtensionDeps{Typing: provider}
	req := &slidingsync.RequestExtensions{
		Typing: &slidingsync.TypingExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	// Only subscribe to room1.
	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!room1:example.com"}, false)
	if resp == nil || resp.Typing == nil {
		t.Fatal("expected non-nil typing response")
	}
	if _, ok := resp.Typing.Rooms["!room2:example.com"]; ok {
		t.Error("room2 should not appear in typing response — client is not subscribed")
	}
	if _, ok := resp.Typing.Rooms["!room1:example.com"]; !ok {
		t.Error("room1 should appear in typing response")
	}
}

// ---------------------------------------------------------------------------
// Receipts extension tests
// ---------------------------------------------------------------------------

func TestProcessReceiptsBasic(t *testing.T) {
	t.Parallel()
	receipts := []slidingsync.ReceiptEvent{
		{RoomID: "!room1:example.com", EventID: "$event1", UserID: "@alice:example.com", Type: "m.read", Timestamp: 1234},
	}
	provider := &mockReceiptProvider{receipts: receipts, lastPos: 10}
	deps := &slidingsync.ExtensionDeps{Receipts: provider}
	req := &slidingsync.RequestExtensions{
		Receipts: &slidingsync.ReceiptsExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!room1:example.com"}, false)
	if resp == nil || resp.Receipts == nil {
		t.Fatal("expected non-nil receipts response")
	}
	if _, ok := resp.Receipts.Rooms["!room1:example.com"]; !ok {
		t.Error("expected receipt for room1")
	}
}

func TestProcessReceiptsPrivateFiltered(t *testing.T) {
	t.Parallel()
	// A private receipt for bob should not be visible to alice.
	receipts := []slidingsync.ReceiptEvent{
		{RoomID: "!room1:example.com", EventID: "$e1", UserID: "@bob:example.com", Type: "m.read.private", Timestamp: 100},
		{RoomID: "!room1:example.com", EventID: "$e1", UserID: "@alice:example.com", Type: "m.read", Timestamp: 200},
	}
	provider := &mockReceiptProvider{receipts: receipts, lastPos: 5}
	deps := &slidingsync.ExtensionDeps{Receipts: provider}
	req := &slidingsync.RequestExtensions{
		Receipts: &slidingsync.ReceiptsExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn() // UserID == "@alice:example.com"

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!room1:example.com"}, false)
	if resp == nil || resp.Receipts == nil {
		t.Fatal("expected non-nil receipts response")
	}
	raw := resp.Receipts.Rooms["!room1:example.com"]
	// The raw JSON is the eventID-keyed map. Check that bob's private receipt is absent.
	var parsed map[string]map[string]any // eventID -> type -> ...
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("failed to unmarshal receipt content: %v", err)
	}
	eventData := parsed["$e1"]
	if _, ok := eventData["m.read.private"]; ok {
		// bob's private receipt should have been filtered out; alice's own would be ok
		// check if it's bob's or alice's
		privateData, _ := json.Marshal(eventData["m.read.private"])
		if string(privateData) != "" {
			// Check that @bob is not present
			if _, bobPresent := eventData["m.read.private"].(map[string]any)["@bob:example.com"]; bobPresent {
				t.Error("bob's private receipt should have been filtered out")
			}
		}
	}
}

func TestProcessReceiptsUpdatesPosition(t *testing.T) {
	t.Parallel()
	provider := &mockReceiptProvider{
		receipts: []slidingsync.ReceiptEvent{{RoomID: "!r:example.com", EventID: "$e", UserID: "@alice:example.com", Type: "m.read", Timestamp: 1}},
		lastPos:  42,
	}
	deps := &slidingsync.ExtensionDeps{Receipts: provider}
	req := &slidingsync.RequestExtensions{
		Receipts: &slidingsync.ReceiptsExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!r:example.com"}, false)
	if conn.LastReceiptPos != 42 {
		t.Errorf("LastReceiptPos: got %d, want 42", conn.LastReceiptPos)
	}
}

// ---------------------------------------------------------------------------
// Account data extension tests
// ---------------------------------------------------------------------------

func TestProcessAccountDataGlobal(t *testing.T) {
	t.Parallel()
	provider := &mockAccountDataProvider{
		dataTypes: map[string][]string{"": {"m.push_rules"}},
		content:   map[string]map[string][]byte{"": {"m.push_rules": []byte(`{"global":{}}`)}},
		newPos:    7,
	}
	deps := &slidingsync.ExtensionDeps{AccountData: provider}
	req := &slidingsync.RequestExtensions{
		AccountData: &slidingsync.AccountDataExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if resp == nil || resp.AccountData == nil {
		t.Fatal("expected non-nil account data response")
	}
	if len(resp.AccountData.Global) == 0 {
		t.Error("expected at least one global account data event")
	}
}

func TestProcessAccountDataRoomScoped(t *testing.T) {
	t.Parallel()
	provider := &mockAccountDataProvider{
		dataTypes: map[string][]string{
			"!subscribed:example.com":   {"m.tag"},
			"!unsubscribed:example.com": {"m.tag"},
		},
		content: map[string]map[string][]byte{
			"!subscribed:example.com":   {"m.tag": []byte(`{"tags":{}}`)},
			"!unsubscribed:example.com": {"m.tag": []byte(`{"tags":{}}`)},
		},
		newPos: 3,
	}
	deps := &slidingsync.ExtensionDeps{AccountData: provider}
	req := &slidingsync.RequestExtensions{
		AccountData: &slidingsync.AccountDataExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	// Only subscribed to one room.
	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!subscribed:example.com"}, false)
	if resp == nil || resp.AccountData == nil {
		t.Fatal("expected non-nil account data response")
	}
	if _, ok := resp.AccountData.Rooms["!unsubscribed:example.com"]; ok {
		t.Error("unsubscribed room should not appear in account data response")
	}
	if _, ok := resp.AccountData.Rooms["!subscribed:example.com"]; !ok {
		t.Error("subscribed room should appear in account data response")
	}
}

func TestProcessAccountDataUpdatesPosition(t *testing.T) {
	t.Parallel()
	provider := &mockAccountDataProvider{
		dataTypes: map[string][]string{"": {"m.push_rules"}},
		content:   map[string]map[string][]byte{"": {"m.push_rules": []byte(`{}`)}},
		newPos:    99,
	}
	deps := &slidingsync.ExtensionDeps{AccountData: provider}
	req := &slidingsync.RequestExtensions{
		AccountData: &slidingsync.AccountDataExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if conn.LastAccountDataPos != 99 {
		t.Errorf("LastAccountDataPos: got %d, want 99", conn.LastAccountDataPos)
	}
}

// ---------------------------------------------------------------------------
// To-device extension tests
// ---------------------------------------------------------------------------

func TestProcessToDeviceBasic(t *testing.T) {
	t.Parallel()
	msgs := []slidingsync.SendToDeviceMsg{
		{Sender: "@bob:example.com", Type: "m.room_key", Content: json.RawMessage(`{"key":"value"}`)},
	}
	provider := &mockSendToDeviceProvider{msgs: msgs, newPos: 5}
	deps := &slidingsync.ExtensionDeps{SendToDevice: provider}
	req := &slidingsync.RequestExtensions{
		ToDevice: &slidingsync.ToDeviceExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if resp == nil || resp.ToDevice == nil {
		t.Fatal("expected non-nil to-device response")
	}
	if len(resp.ToDevice.Events) != 1 {
		t.Errorf("expected 1 to-device event, got %d", len(resp.ToDevice.Events))
	}
}

func TestProcessToDeviceNextBatch(t *testing.T) {
	t.Parallel()
	provider := &mockSendToDeviceProvider{
		msgs:   []slidingsync.SendToDeviceMsg{{Sender: "@b:e.com", Type: "m.x", Content: json.RawMessage(`{}`)}},
		newPos: 17,
	}
	deps := &slidingsync.ExtensionDeps{SendToDevice: provider}
	req := &slidingsync.RequestExtensions{
		ToDevice: &slidingsync.ToDeviceExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if resp == nil || resp.ToDevice == nil {
		t.Fatal("expected non-nil to-device response")
	}
	if resp.ToDevice.NextBatch != "17" {
		t.Errorf("NextBatch: got %q, want %q", resp.ToDevice.NextBatch, "17")
	}
}

func TestProcessToDeviceUpdatesPosition(t *testing.T) {
	t.Parallel()
	provider := &mockSendToDeviceProvider{
		msgs:   []slidingsync.SendToDeviceMsg{{Sender: "@b:e.com", Type: "m.x", Content: json.RawMessage(`{}`)}},
		newPos: 23,
	}
	deps := &slidingsync.ExtensionDeps{SendToDevice: provider}
	req := &slidingsync.RequestExtensions{
		ToDevice: &slidingsync.ToDeviceExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if conn.LastToDevicePos != 23 {
		t.Errorf("LastToDevicePos: got %d, want 23", conn.LastToDevicePos)
	}
}

// ---------------------------------------------------------------------------
// E2EE extension tests
// ---------------------------------------------------------------------------

func TestProcessE2EEDeviceLists(t *testing.T) {
	t.Parallel()
	provider := &mockDeviceListProvider{
		changedUsers: []string{"@bob:example.com", "@charlie:example.com"},
		latestOffset: 10,
		otkCounts:    map[string]int{"signed_curve25519": 5},
	}
	deps := &slidingsync.ExtensionDeps{DeviceList: provider}
	req := &slidingsync.RequestExtensions{
		E2EE: &slidingsync.E2EEExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if resp == nil || resp.E2EE == nil {
		t.Fatal("expected non-nil E2EE response")
	}
	if resp.E2EE.DeviceLists == nil {
		t.Fatal("expected non-nil device lists")
	}
	if len(resp.E2EE.DeviceLists.Changed) != 2 {
		t.Errorf("changed users: got %d, want 2", len(resp.E2EE.DeviceLists.Changed))
	}
}

func TestProcessE2EEOTKCounts(t *testing.T) {
	t.Parallel()
	provider := &mockDeviceListProvider{
		latestOffset: 1,
		otkCounts:    map[string]int{"signed_curve25519": 3, "curve25519": 10},
	}
	deps := &slidingsync.ExtensionDeps{DeviceList: provider}
	req := &slidingsync.RequestExtensions{
		E2EE: &slidingsync.E2EEExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if resp == nil || resp.E2EE == nil {
		t.Fatal("expected non-nil E2EE response")
	}
	if resp.E2EE.DeviceOneTimeKeysCount["signed_curve25519"] != 3 {
		t.Errorf("OTK count for signed_curve25519: got %d, want 3", resp.E2EE.DeviceOneTimeKeysCount["signed_curve25519"])
	}
}

func TestProcessE2EEUpdatesPosition(t *testing.T) {
	t.Parallel()
	provider := &mockDeviceListProvider{
		changedUsers: []string{"@x:example.com"},
		latestOffset: 55,
	}
	deps := &slidingsync.ExtensionDeps{DeviceList: provider}
	req := &slidingsync.RequestExtensions{
		E2EE: &slidingsync.E2EEExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if conn.LastDeviceListPos != 55 {
		t.Errorf("LastDeviceListPos: got %d, want 55", conn.LastDeviceListPos)
	}
}

// ---------------------------------------------------------------------------
// Presence extension tests
// ---------------------------------------------------------------------------

func TestProcessPresenceBasic(t *testing.T) {
	t.Parallel()
	presences := []slidingsync.PresenceEvent{
		{UserID: "@alice:example.com", Presence: "online", LastActiveAgo: 0, StreamPos: 5},
	}
	provider := &mockPresenceProvider{presences: presences}
	deps := &slidingsync.ExtensionDeps{Presence: provider}
	req := &slidingsync.RequestExtensions{
		Presence: &slidingsync.PresenceExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if resp == nil || resp.Presence == nil {
		t.Fatal("expected non-nil presence response")
	}
	if len(resp.Presence.Events) != 1 {
		t.Errorf("expected 1 presence event, got %d", len(resp.Presence.Events))
	}
}

func TestProcessPresenceUpdatesPosition(t *testing.T) {
	t.Parallel()
	presences := []slidingsync.PresenceEvent{
		{UserID: "@alice:example.com", Presence: "online", StreamPos: 8},
		{UserID: "@bob:example.com", Presence: "offline", StreamPos: 12},
	}
	provider := &mockPresenceProvider{presences: presences}
	deps := &slidingsync.ExtensionDeps{Presence: provider}
	req := &slidingsync.RequestExtensions{
		Presence: &slidingsync.PresenceExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	slidingsync.ProcessExtensions(context.Background(), req, conn, deps, nil, false)
	if conn.LastPresencePos != 12 {
		t.Errorf("LastPresencePos: got %d, want 12", conn.LastPresencePos)
	}
}

// ---------------------------------------------------------------------------
// Initial sync tests
// ---------------------------------------------------------------------------

func TestProcessExtensionsInitialSync(t *testing.T) {
	t.Parallel()
	// Verify that on initial sync the from position passed to providers is always 0
	// regardless of what the conn state holds.
	//
	// We test this by pre-setting high Last*Pos values and checking that providers
	// still receive a "from" call that exercises the initial path.
	var receivedFromPos int64 = -1

	// Capture the from position by wrapping the typing provider.
	provider := &capturingTypingProvider{
		inner: &mockTypingProvider{
			data:         map[string][]string{"!r:e.com": {"@alice:example.com"}},
			updatedAfter: map[string]int64{"!r:e.com": 1}, // changed at pos 1; visible when fromPos=0
		},
		capturePos: &receivedFromPos,
	}

	deps := &slidingsync.ExtensionDeps{Typing: provider}
	req := &slidingsync.RequestExtensions{
		Typing: &slidingsync.TypingExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()
	conn.LastTypingPos = 999 // high value that should be overridden on initial sync

	slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!r:e.com"}, true /* isInitial */)

	// The captured position must be 0 (initial sync always starts from 0).
	if receivedFromPos != 0 {
		t.Errorf("initial sync: expected from position 0, got %d", receivedFromPos)
	}
}

// capturingTypingProvider wraps a TypingProvider and captures the position argument.
type capturingTypingProvider struct {
	inner      slidingsync.TypingProvider
	capturePos *int64
}

func (c *capturingTypingProvider) GetTypingUsersIfUpdatedAfter(roomID string, position int64) ([]string, bool) {
	*c.capturePos = position
	return c.inner.GetTypingUsersIfUpdatedAfter(roomID, position)
}

// ---------------------------------------------------------------------------
// Partial failure test
// ---------------------------------------------------------------------------

func TestProcessExtensionsPartialFailure(t *testing.T) {
	t.Parallel()
	// Receipts provider returns an error; typing provider works fine.
	// The response should still contain typing data.
	typingProvider := &mockTypingProvider{
		data:         map[string][]string{"!r:e.com": {"@alice:example.com"}},
		updatedAfter: map[string]int64{"!r:e.com": 1},
	}
	receiptProvider := &mockReceiptProvider{err: errors.New("db failure")}

	deps := &slidingsync.ExtensionDeps{
		Typing:   typingProvider,
		Receipts: receiptProvider,
	}
	req := &slidingsync.RequestExtensions{
		Typing:   &slidingsync.TypingExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
		Receipts: &slidingsync.ReceiptsExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}
	conn := newConn()

	resp := slidingsync.ProcessExtensions(context.Background(), req, conn, deps, []string{"!r:e.com"}, false)
	if resp == nil {
		t.Fatal("expected non-nil response even when one extension fails")
	}
	if resp.Typing == nil {
		t.Error("expected typing data to be present even when receipts fail")
	}
	if resp.Receipts != nil {
		t.Error("expected receipts to be nil when provider returns error")
	}
}
