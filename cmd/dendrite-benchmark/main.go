// Copyright 2025 VoIPGrid
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

// dendrite-benchmark is a performance benchmarking tool for Dendrite.
// It measures room creation, /sync, and admin API performance to validate
// whether Dendrite can replace Synapse for VoIPGrid's use case.
//
// Usage:
//
//	dendrite-benchmark -url http://localhost:8008 -admin-token <token> -users 10 -rooms 100
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	baseURL    = flag.String("url", "http://localhost:8008", "Dendrite base URL")
	adminToken = flag.String("admin-token", "", "Admin access token (from shared secret registration)")
	numUsers   = flag.Int("users", 10, "Number of test users to create")
	numRooms   = flag.Int("rooms", 100, "Number of rooms for room creation benchmark")
	concurrent = flag.Int("concurrent", 10, "Number of concurrent room creation workers")
	sharedSecret = flag.String("shared-secret", "", "Registration shared secret (for creating test users)")
)

type benchResult struct {
	Name       string
	Count      int
	TotalTime  time.Duration
	Durations  []time.Duration
	Errors     int
}

func (r *benchResult) P(pct float64) time.Duration {
	if len(r.Durations) == 0 {
		return 0
	}
	sort.Slice(r.Durations, func(i, j int) bool { return r.Durations[i] < r.Durations[j] })
	idx := int(math.Ceil(float64(len(r.Durations))*pct/100)) - 1
	if idx < 0 {
		idx = 0
	}
	return r.Durations[idx]
}

func (r *benchResult) Mean() time.Duration {
	if len(r.Durations) == 0 {
		return 0
	}
	var total time.Duration
	for _, d := range r.Durations {
		total += d
	}
	return total / time.Duration(len(r.Durations))
}

func (r *benchResult) Print() {
	fmt.Printf("\n=== %s ===\n", r.Name)
	fmt.Printf("  Total:   %v\n", r.TotalTime.Round(time.Millisecond))
	fmt.Printf("  Count:   %d (errors: %d)\n", r.Count, r.Errors)
	fmt.Printf("  Mean:    %v\n", r.Mean().Round(time.Millisecond))
	fmt.Printf("  P50:     %v\n", r.P(50).Round(time.Millisecond))
	fmt.Printf("  P95:     %v\n", r.P(95).Round(time.Millisecond))
	fmt.Printf("  P99:     %v\n", r.P(99).Round(time.Millisecond))
	if r.TotalTime > 0 {
		rps := float64(len(r.Durations)) / r.TotalTime.Seconds()
		fmt.Printf("  RPS:     %.1f\n", rps)
	}
}

type client struct {
	http     *http.Client
	baseURL  string
	token    string
	userID   string
}

func newClient(baseURL, token string) *client {
	return &client{
		http:    &http.Client{Timeout: 30 * time.Second},
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
	}
}

func (c *client) do(method, path string, body interface{}) (map[string]interface{}, int, error) {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequest(method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}

	var result map[string]interface{}
	if len(respBody) > 0 {
		_ = json.Unmarshal(respBody, &result)
	}

	return result, resp.StatusCode, nil
}

func (c *client) register(username, password string) error {
	body := map[string]interface{}{
		"username": username,
		"password": password,
		"auth": map[string]interface{}{
			"type": "m.login.dummy",
		},
	}
	if *sharedSecret != "" {
		body["auth"] = map[string]interface{}{
			"type": "m.login.shared_secret",
		}
	}

	resp, code, err := c.do("POST", "/_matrix/client/v3/register", body)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("register failed (%d): %v", code, resp)
	}
	if token, ok := resp["access_token"].(string); ok {
		c.token = token
	}
	if userID, ok := resp["user_id"].(string); ok {
		c.userID = userID
	}
	return nil
}

func (c *client) login(username, password string) error {
	body := map[string]interface{}{
		"type": "m.login.password",
		"identifier": map[string]interface{}{
			"type": "m.id.user",
			"user": username,
		},
		"password": password,
	}
	resp, code, err := c.do("POST", "/_matrix/client/v3/login", body)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("login failed (%d): %v", code, resp)
	}
	if token, ok := resp["access_token"].(string); ok {
		c.token = token
	}
	if userID, ok := resp["user_id"].(string); ok {
		c.userID = userID
	}
	return nil
}

func (c *client) createRoom(name string) (string, time.Duration, error) {
	body := map[string]interface{}{
		"name":       name,
		"visibility": "private",
		"preset":     "private_chat",
	}
	start := time.Now()
	resp, code, err := c.do("POST", "/_matrix/client/v3/createRoom", body)
	elapsed := time.Since(start)
	if err != nil {
		return "", elapsed, err
	}
	if code != 200 {
		return "", elapsed, fmt.Errorf("createRoom failed (%d): %v", code, resp)
	}
	roomID, _ := resp["room_id"].(string)
	return roomID, elapsed, nil
}

func (c *client) initialSync() (time.Duration, error) {
	start := time.Now()
	_, code, err := c.do("GET", "/_matrix/client/v3/sync?timeout=0", nil)
	elapsed := time.Since(start)
	if err != nil {
		return elapsed, err
	}
	if code != 200 {
		return elapsed, fmt.Errorf("sync failed (%d)", code)
	}
	return elapsed, nil
}

func (c *client) adminJoin(roomID, userID string) (time.Duration, error) {
	body := map[string]interface{}{
		"user_id": userID,
	}
	start := time.Now()
	_, code, err := c.do("POST", "/_synapse/admin/v1/join/"+roomID, body)
	elapsed := time.Since(start)
	if err != nil {
		return elapsed, err
	}
	if code != 200 {
		return elapsed, fmt.Errorf("admin join failed (%d)", code)
	}
	return elapsed, nil
}

func main() {
	flag.Parse()

	if *adminToken == "" {
		fmt.Fprintln(os.Stderr, "Error: -admin-token is required")
		flag.Usage()
		os.Exit(1)
	}

	fmt.Println("Dendrite Performance Benchmark")
	fmt.Printf("  URL:        %s\n", *baseURL)
	fmt.Printf("  Users:      %d\n", *numUsers)
	fmt.Printf("  Rooms:      %d\n", *numRooms)
	fmt.Printf("  Concurrent: %d\n", *concurrent)
	fmt.Println()

	adminClient := newClient(*baseURL, *adminToken)

	// Verify connection
	_, code, err := adminClient.do("GET", "/_matrix/client/v3/login", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot connect to %s: %v\n", *baseURL, err)
		os.Exit(1)
	}
	if code != 200 {
		fmt.Fprintf(os.Stderr, "Unexpected status %d from server\n", code)
		os.Exit(1)
	}
	fmt.Println("Connected to server.")

	// Create test users
	fmt.Printf("Creating %d test users...\n", *numUsers)
	users := make([]*client, *numUsers)
	for i := 0; i < *numUsers; i++ {
		c := newClient(*baseURL, "")
		username := fmt.Sprintf("benchuser_%d", i)
		password := fmt.Sprintf("benchpass_%d", i)

		// Try login first (user may already exist from create-account)
		err := c.login(username, password)
		if err != nil {
			// Try registration
			err = c.register(username, password)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Cannot create/login user %s: %v\n", username, err)
				os.Exit(1)
			}
		}
		users[i] = c
	}
	fmt.Printf("  %d users ready.\n\n", len(users))

	// Benchmark 1: Sequential room creation
	fmt.Println("Benchmark 1: Sequential room creation")
	seqResult := &benchResult{Name: "Sequential Room Creation"}
	start := time.Now()
	for i := 0; i < *numRooms; i++ {
		_, elapsed, err := users[i%len(users)].createRoom(fmt.Sprintf("bench-seq-%d", i))
		seqResult.Count++
		if err != nil {
			seqResult.Errors++
			fmt.Fprintf(os.Stderr, "  Error creating room %d: %v\n", i, err)
		} else {
			seqResult.Durations = append(seqResult.Durations, elapsed)
		}
		if (i+1)%50 == 0 {
			fmt.Printf("  Progress: %d/%d rooms\n", i+1, *numRooms)
		}
	}
	seqResult.TotalTime = time.Since(start)
	seqResult.Print()

	// Benchmark 2: Concurrent room creation
	fmt.Printf("\nBenchmark 2: Concurrent room creation (%d workers)\n", *concurrent)
	concResult := &benchResult{Name: fmt.Sprintf("Concurrent Room Creation (%d workers)", *concurrent)}
	var mu sync.Mutex
	var wg sync.WaitGroup
	roomChan := make(chan int, *numRooms)
	for i := 0; i < *numRooms; i++ {
		roomChan <- i
	}
	close(roomChan)

	start = time.Now()
	for w := 0; w < *concurrent; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			c := users[workerID%len(users)]
			for i := range roomChan {
				_, elapsed, err := c.createRoom(fmt.Sprintf("bench-conc-%d", i))
				mu.Lock()
				concResult.Count++
				if err != nil {
					concResult.Errors++
				} else {
					concResult.Durations = append(concResult.Durations, elapsed)
				}
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()
	concResult.TotalTime = time.Since(start)
	concResult.Print()

	// Benchmark 3: Initial sync with varying room counts
	fmt.Println("\nBenchmark 3: Initial sync latency")
	syncResult := &benchResult{Name: "Initial Sync"}
	for _, user := range users {
		elapsed, err := user.initialSync()
		syncResult.Count++
		if err != nil {
			syncResult.Errors++
			fmt.Fprintf(os.Stderr, "  Sync error: %v\n", err)
		} else {
			syncResult.Durations = append(syncResult.Durations, elapsed)
		}
	}
	syncResult.TotalTime = func() time.Duration {
		var t time.Duration
		for _, d := range syncResult.Durations {
			t += d
		}
		return t
	}()
	syncResult.Print()

	// Benchmark 4: Admin join API
	fmt.Println("\nBenchmark 4: Admin join API")
	joinResult := &benchResult{Name: "Admin Join"}
	// Create a target room
	targetRoomID, _, err := adminClient.createRoom("bench-admin-join-target")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot create target room: %v\n", err)
	} else {
		start = time.Now()
		for i, user := range users {
			elapsed, err := adminClient.adminJoin(targetRoomID, user.userID)
			joinResult.Count++
			if err != nil {
				joinResult.Errors++
				if i < 3 {
					fmt.Fprintf(os.Stderr, "  Join error for %s: %v\n", user.userID, err)
				}
			} else {
				joinResult.Durations = append(joinResult.Durations, elapsed)
			}
		}
		joinResult.TotalTime = time.Since(start)
		joinResult.Print()
	}

	// Summary
	fmt.Println("\n" + strings.Repeat("=", 60))
	fmt.Println("BENCHMARK SUMMARY")
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("%-35s  %8s  %8s  %8s\n", "Benchmark", "P50", "P95", "P99")
	fmt.Println(strings.Repeat("-", 60))
	for _, r := range []*benchResult{seqResult, concResult, syncResult, joinResult} {
		if len(r.Durations) > 0 {
			fmt.Printf("%-35s  %8v  %8v  %8v\n",
				r.Name,
				r.P(50).Round(time.Millisecond),
				r.P(95).Round(time.Millisecond),
				r.P(99).Round(time.Millisecond),
			)
		}
	}
	fmt.Println(strings.Repeat("=", 60))
}
