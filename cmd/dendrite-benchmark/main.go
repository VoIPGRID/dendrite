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
	"sync/atomic"
	"time"
)

var (
	baseURL      = flag.String("url", "http://localhost:8008", "Dendrite base URL")
	adminToken   = flag.String("admin-token", "", "Admin access token (from shared secret registration)")
	numUsers     = flag.Int("users", 10, "Number of test users to create")
	numRooms     = flag.Int("rooms", 100, "Number of rooms for room creation benchmark")
	concurrent   = flag.Int("concurrent", 10, "Number of concurrent room creation workers")
	sharedSecret = flag.String("shared-secret", "", "Registration shared secret (for creating test users)")
	scaleTest    = flag.Bool("scale-test", false, "Run admin join scale test (10, 100, 1000, 10000 rooms)")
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

func createRoomsConcurrently(users []*client, count, workers int, prefix string) []string {
	rooms := make([]string, count)
	roomChan := make(chan int, count)
	for i := 0; i < count; i++ {
		roomChan <- i
	}
	close(roomChan)

	var mu sync.Mutex
	var wg sync.WaitGroup
	var created int64
	var errors int64

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			c := users[workerID%len(users)]
			for i := range roomChan {
				roomID, _, err := c.createRoom(fmt.Sprintf("%s-%d", prefix, i))
				if err != nil {
					atomic.AddInt64(&errors, 1)
					n := atomic.AddInt64(&created, 1)
					if errors <= 3 {
						fmt.Fprintf(os.Stderr, "  Room %d error: %v\n", i, err)
					}
					if n%1000 == 0 || int(n) == count {
						fmt.Printf("  Progress: %d/%d rooms (errors: %d)\n", n, count, atomic.LoadInt64(&errors))
					}
				} else {
					mu.Lock()
					rooms[i] = roomID
					mu.Unlock()
					n := atomic.AddInt64(&created, 1)
					if n%1000 == 0 || int(n) == count {
						fmt.Printf("  Progress: %d/%d rooms\n", n, count)
					}
				}
			}
		}(w)
	}
	wg.Wait()
	return rooms
}

func runScaleTest(adminClient *client, users []*client) {
	scales := []int{10, 100, 1000, 10000}
	maxRooms := scales[len(scales)-1]
	workers := 30

	fmt.Println("=== Admin Join Scale Test ===")
	fmt.Printf("  Scales: %v\n", scales)
	fmt.Printf("  Target: join one user into all rooms progressively\n\n")

	// Step 1: Create all rooms concurrently.
	fmt.Printf("Phase 1: Creating %d rooms (%d workers)...\n", maxRooms, workers)
	createStart := time.Now()
	rooms := createRoomsConcurrently(users, maxRooms, workers, "scale")
	createElapsed := time.Since(createStart)

	// Count valid rooms.
	validRooms := 0
	for _, r := range rooms {
		if r != "" {
			validRooms++
		}
	}
	fmt.Printf("  Done: %d rooms created in %v (%.1f rooms/sec)\n\n",
		validRooms, createElapsed.Round(time.Second),
		float64(validRooms)/createElapsed.Seconds())

	// Step 2: Progressive admin join — measure latency at each scale tier.
	targetUser := users[0]
	prevScale := 0
	var allJoinResults []*benchResult

	for _, scale := range scales {
		batchSize := scale - prevScale
		fmt.Printf("Phase 2: Joining user into rooms %d→%d (batch: %d, total: %d)...\n",
			prevScale+1, scale, batchSize, scale)

		result := &benchResult{
			Name: fmt.Sprintf("Admin Join (rooms %d→%d, total %d)", prevScale+1, scale, scale),
		}

		batchStart := time.Now()
		for i := prevScale; i < scale; i++ {
			if rooms[i] == "" {
				result.Errors++
				result.Count++
				continue
			}
			elapsed, err := adminClient.adminJoin(rooms[i], targetUser.userID)
			result.Count++
			if err != nil {
				result.Errors++
				if result.Errors <= 3 {
					fmt.Fprintf(os.Stderr, "  Join error at room %d: %v\n", i, err)
				}
			} else {
				result.Durations = append(result.Durations, elapsed)
			}
			done := i - prevScale + 1
			if done%100 == 0 || done == batchSize {
				fmt.Printf("  Progress: %d/%d joins\n", done, batchSize)
			}
		}
		result.TotalTime = time.Since(batchStart)
		result.Print()
		allJoinResults = append(allJoinResults, result)

		// Measure sync latency at this scale checkpoint.
		syncStart := time.Now()
		_, code, syncErr := targetUser.do("GET", "/_matrix/client/v3/sync?timeout=0", nil)
		syncElapsed := time.Since(syncStart)
		if syncErr != nil || code != 200 {
			fmt.Printf("  Sync at %d rooms: error (%v, status %d)\n", scale, syncErr, code)
		} else {
			fmt.Printf("  Sync at %d rooms: %v\n", scale, syncElapsed.Round(time.Millisecond))
		}
		fmt.Println()

		prevScale = scale
	}

	// Step 3: Concurrent join throughput test.
	// Use a fresh user for each concurrency level to avoid "already joined" errors.
	concurrencyLevels := []int{1, 5, 10, 20, 50}
	roomsPerTest := 1000
	var concJoinResults []*benchResult

	fmt.Println("Phase 3: Concurrent admin join throughput test")
	fmt.Printf("  Rooms per test: %d\n", roomsPerTest)
	fmt.Printf("  Concurrency levels: %v\n", concurrencyLevels)

	// We need fresh rooms for each concurrency level (can't re-join).
	// Create them in one batch upfront.
	totalConcRooms := len(concurrencyLevels) * roomsPerTest
	fmt.Printf("  Creating %d rooms for concurrency tests...\n", totalConcRooms)
	concRoomStart := time.Now()
	concRooms := createRoomsConcurrently(users, totalConcRooms, workers, "conc-join")
	fmt.Printf("  Done in %v\n\n", time.Since(concRoomStart).Round(time.Second))

	for levelIdx, numWorkers := range concurrencyLevels {
		// Use an existing bench user (different one per level to start with 0
		// room memberships in the concurrency test rooms).
		freshUser := users[(levelIdx+1)%len(users)]

		// Slice of rooms for this concurrency level.
		startIdx := levelIdx * roomsPerTest
		endIdx := startIdx + roomsPerTest
		testRooms := concRooms[startIdx:endIdx]

		result := &benchResult{
			Name: fmt.Sprintf("Concurrent Join (%d workers)", numWorkers),
		}

		fmt.Printf("  Testing %d workers, %d rooms...\n", numWorkers, roomsPerTest)

		roomCh := make(chan int, roomsPerTest)
		for i := 0; i < roomsPerTest; i++ {
			roomCh <- i
		}
		close(roomCh)

		var mu sync.Mutex
		var wg sync.WaitGroup

		batchStart := time.Now()
		for w := 0; w < numWorkers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range roomCh {
					if testRooms[i] == "" {
						mu.Lock()
						result.Errors++
						result.Count++
						mu.Unlock()
						continue
					}
					elapsed, err := adminClient.adminJoin(testRooms[i], freshUser.userID)
					mu.Lock()
					result.Count++
					if err != nil {
						result.Errors++
					} else {
						result.Durations = append(result.Durations, elapsed)
					}
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		result.TotalTime = time.Since(batchStart)
		result.Print()
		concJoinResults = append(concJoinResults, result)
	}

	// Summary table — sequential scale tiers.
	fmt.Println("\n" + strings.Repeat("=", 78))
	fmt.Println("SEQUENTIAL SCALE TEST SUMMARY")
	fmt.Println(strings.Repeat("=", 78))
	fmt.Printf("%-38s  %8s  %8s  %8s  %6s  %6s\n",
		"Tier", "Mean", "P50", "P95", "P99", "Errors")
	fmt.Println(strings.Repeat("-", 78))
	for _, r := range allJoinResults {
		fmt.Printf("%-38s  %8v  %8v  %8v  %6v  %6d\n",
			r.Name,
			r.Mean().Round(time.Millisecond),
			r.P(50).Round(time.Millisecond),
			r.P(95).Round(time.Millisecond),
			r.P(99).Round(time.Millisecond),
			r.Errors,
		)
	}
	fmt.Println(strings.Repeat("=", 78))

	// Summary table — concurrent throughput.
	fmt.Println("\n" + strings.Repeat("=", 78))
	fmt.Println("CONCURRENT JOIN THROUGHPUT SUMMARY")
	fmt.Println(strings.Repeat("=", 78))
	fmt.Printf("%-30s  %8s  %8s  %8s  %8s  %6s\n",
		"Workers", "Mean", "P50", "P95", "RPS", "Errors")
	fmt.Println(strings.Repeat("-", 78))
	for _, r := range concJoinResults {
		rps := float64(len(r.Durations)) / r.TotalTime.Seconds()
		fmt.Printf("%-30s  %8v  %8v  %8v  %8.1f  %6d\n",
			r.Name,
			r.Mean().Round(time.Millisecond),
			r.P(50).Round(time.Millisecond),
			r.P(95).Round(time.Millisecond),
			rps,
			r.Errors,
		)
	}
	fmt.Println(strings.Repeat("=", 78))

	// Total stats.
	var totalJoins int
	var totalErrors int
	var totalTime time.Duration
	for _, r := range allJoinResults {
		totalJoins += len(r.Durations)
		totalErrors += r.Errors
		totalTime += r.TotalTime
	}
	fmt.Printf("\nSequential: %d joins in %v (%d errors)\n",
		totalJoins, totalTime.Round(time.Second), totalErrors)
	fmt.Printf("Room creation: %d rooms in %v\n", validRooms, createElapsed.Round(time.Second))
}

func main() {
	flag.Parse()

	if *adminToken == "" {
		fmt.Fprintln(os.Stderr, "Error: -admin-token is required")
		flag.Usage()
		os.Exit(1)
	}

	adminClient := newClient(*baseURL, *adminToken)

	// Verify connection.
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

	// Create test users.
	fmt.Printf("Creating %d test users...\n", *numUsers)
	users := make([]*client, *numUsers)
	for i := 0; i < *numUsers; i++ {
		c := newClient(*baseURL, "")
		username := fmt.Sprintf("benchuser_%d", i)
		password := fmt.Sprintf("benchpass_%d", i)

		// Try login first (user may already exist).
		loginErr := c.login(username, password)
		if loginErr != nil {
			regErr := c.register(username, password)
			if regErr != nil {
				fmt.Fprintf(os.Stderr, "Cannot create/login user %s: %v\n", username, regErr)
				os.Exit(1)
			}
		}
		users[i] = c
	}
	fmt.Printf("  %d users ready.\n\n", len(users))

	if *scaleTest {
		runScaleTest(adminClient, users)
		return
	}

	// Standard benchmarks.
	fmt.Println("Dendrite Performance Benchmark")
	fmt.Printf("  URL:        %s\n", *baseURL)
	fmt.Printf("  Users:      %d\n", *numUsers)
	fmt.Printf("  Rooms:      %d\n", *numRooms)
	fmt.Printf("  Concurrent: %d\n", *concurrent)
	fmt.Println()

	// Benchmark 1: Sequential room creation.
	fmt.Println("Benchmark 1: Sequential room creation")
	seqResult := &benchResult{Name: "Sequential Room Creation"}
	start := time.Now()
	for i := 0; i < *numRooms; i++ {
		_, elapsed, createErr := users[i%len(users)].createRoom(fmt.Sprintf("bench-seq-%d", i))
		seqResult.Count++
		if createErr != nil {
			seqResult.Errors++
			fmt.Fprintf(os.Stderr, "  Error creating room %d: %v\n", i, createErr)
		} else {
			seqResult.Durations = append(seqResult.Durations, elapsed)
		}
		if (i+1)%50 == 0 {
			fmt.Printf("  Progress: %d/%d rooms\n", i+1, *numRooms)
		}
	}
	seqResult.TotalTime = time.Since(start)
	seqResult.Print()

	// Benchmark 2: Concurrent room creation.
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
				_, elapsed, createErr := c.createRoom(fmt.Sprintf("bench-conc-%d", i))
				mu.Lock()
				concResult.Count++
				if createErr != nil {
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

	// Benchmark 3: Initial sync.
	fmt.Println("\nBenchmark 3: Initial sync latency")
	syncResult := &benchResult{Name: "Initial Sync"}
	for _, user := range users {
		elapsed, syncErr := user.initialSync()
		syncResult.Count++
		if syncErr != nil {
			syncResult.Errors++
			fmt.Fprintf(os.Stderr, "  Sync error: %v\n", syncErr)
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

	// Benchmark 4: Admin join API.
	fmt.Println("\nBenchmark 4: Admin join API")
	joinResult := &benchResult{Name: "Admin Join"}
	targetRoomID, _, err := adminClient.createRoom("bench-admin-join-target")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot create target room: %v\n", err)
	} else {
		start = time.Now()
		for i, user := range users {
			elapsed, joinErr := adminClient.adminJoin(targetRoomID, user.userID)
			joinResult.Count++
			if joinErr != nil {
				joinResult.Errors++
				if i < 3 {
					fmt.Fprintf(os.Stderr, "  Join error for %s: %v\n", user.userID, joinErr)
				}
			} else {
				joinResult.Durations = append(joinResult.Durations, elapsed)
			}
		}
		joinResult.TotalTime = time.Since(start)
		joinResult.Print()
	}

	// Summary.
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
