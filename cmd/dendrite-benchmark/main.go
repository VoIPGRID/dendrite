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
	"context"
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
	baseURL         = flag.String("url", "http://localhost:8008", "Dendrite base URL")
	adminToken      = flag.String("admin-token", "", "Admin access token (from shared secret registration)")
	numUsers        = flag.Int("users", 10, "Number of test users to create")
	numRooms        = flag.Int("rooms", 100, "Number of rooms for room creation benchmark")
	concurrent      = flag.Int("concurrent", 10, "Number of concurrent room creation workers")
	sharedSecret    = flag.String("shared-secret", "", "Registration shared secret (for creating test users)")
	scaleTest       = flag.Bool("scale-test", false, "Run admin join scale test (10, 100, 1000, 10000 rooms)")
	benchmarks      = flag.String("benchmarks", "all", "Comma-separated benchmarks: incremental-sync,sliding-sync,message-send,mixed,profile,report,all")
	jsonOutput      = flag.String("json-output", "", "Path to write JSON results")
	duration        = flag.Duration("duration", 60*time.Second, "Duration for mixed workload benchmark")
	messageCount    = flag.Int("message-count", 1000, "Number of messages for message-send benchmark")
	pprofURL        = flag.String("pprof-url", "http://localhost:6060", "Dendrite pprof endpoint URL")
	synapseBaseline = flag.String("synapse-baseline", "", "Path to Synapse baseline JSON for comparison")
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

	// Extended benchmark dispatch.
	selected := parseBenchmarks(*benchmarks)
	var allResults []*benchResult
	allResults = append(allResults, seqResult, concResult, syncResult, joinResult)

	// Setup rooms for new benchmarks.
	var benchRooms []string
	if shouldRun(selected, "incremental-sync") || shouldRun(selected, "message-send") || shouldRun(selected, "mixed") {
		fmt.Println("\nSetting up rooms for extended benchmarks...")
		benchRooms = setupRooms(users, 50)
		// Join all users to these rooms (user[0] is already creator/member).
		for _, room := range benchRooms {
			for _, user := range users[1:] {
				_, _, _ = user.do("POST", "/_matrix/client/v3/join/"+room, nil)
			}
		}
	}

	if shouldRun(selected, "sliding-sync") {
		fmt.Println("\nBenchmark: Sliding sync (initial)")
		initResult := benchSlidingSyncInitial(users)
		if initResult != nil {
			initResult.Print()
			allResults = append(allResults, initResult)

			fmt.Println("\nBenchmark: Sliding sync (incremental)")
			incrResult := benchSlidingSyncIncremental(users, benchRooms)
			if incrResult != nil {
				incrResult.Print()
				allResults = append(allResults, incrResult)
			}
		}
	}

	if shouldRun(selected, "incremental-sync") {
		fmt.Println("\nBenchmark: Incremental sync")
		result := benchIncrementalSync(users, benchRooms)
		result.Print()
		allResults = append(allResults, result)
	}

	if shouldRun(selected, "message-send") {
		if len(benchRooms) > 0 {
			fmt.Println("\nBenchmark: Message send (sequential)")
			seqMsgResult := benchMessageSendSequential(users[0], benchRooms[0], *messageCount)
			seqMsgResult.Print()
			allResults = append(allResults, seqMsgResult)

			fmt.Printf("\nBenchmark: Message send (concurrent, %d workers)\n", *concurrent)
			concMsgResult := benchMessageSendConcurrent(users, benchRooms, *messageCount, *concurrent)
			concMsgResult.Print()
			allResults = append(allResults, concMsgResult)
		}
	}

	if shouldRun(selected, "mixed") {
		fmt.Printf("\nBenchmark: Mixed workload (%v duration)\n", *duration)
		mixedResults := benchMixedWorkload(users, benchRooms, *duration)
		for _, r := range mixedResults {
			r.Print()
			allResults = append(allResults, r)
		}
	}

	if shouldRun(selected, "profile") {
		fmt.Println("\nBenchmark: Resource profiling")
		profileDir := "benchmark/profiles"
		if err := collectProfile(*pprofURL, profileDir); err != nil {
			fmt.Fprintf(os.Stderr, "  Profiling skipped: %v\n", err)
		} else {
			fmt.Printf("  Profiles saved to %s/\n", profileDir)
		}
	}

	if shouldRun(selected, "report") || *jsonOutput != "" {
		if *jsonOutput != "" {
			fmt.Printf("\nWriting JSON results to %s\n", *jsonOutput)
			if err := writeJSONResults(allResults, *jsonOutput); err != nil {
				fmt.Fprintf(os.Stderr, "  JSON output failed: %v\n", err)
			}
		}

		fmt.Println("\nGenerating Go/No-Go report...")
		generateReport(allResults, *synapseBaseline)
	}

	// Final extended summary.
	if len(allResults) > 4 {
		fmt.Println("\n" + strings.Repeat("=", 60))
		fmt.Println("EXTENDED BENCHMARK SUMMARY")
		fmt.Println(strings.Repeat("=", 60))
		fmt.Printf("%-35s  %8s  %8s  %8s\n", "Benchmark", "P50", "P95", "P99")
		fmt.Println(strings.Repeat("-", 60))
		for _, r := range allResults {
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
}

// parseBenchmarks parses a comma-separated list of benchmark names.
// If the string is "all", every known benchmark name is returned as selected.
func parseBenchmarks(s string) map[string]bool {
	all := []string{"incremental-sync", "sliding-sync", "message-send", "mixed", "profile", "report"}
	selected := make(map[string]bool)
	if strings.TrimSpace(s) == "all" {
		for _, name := range all {
			selected[name] = true
		}
		return selected
	}
	for _, part := range strings.Split(s, ",") {
		name := strings.TrimSpace(part)
		if name != "" {
			selected[name] = true
		}
	}
	return selected
}

// shouldRun reports whether the named benchmark should be executed given the
// selected set returned by parseBenchmarks.
func shouldRun(selected map[string]bool, name string) bool {
	return selected[name]
}

// setupRooms creates count rooms using users[0] and returns their room IDs.
// Rooms that fail to create are omitted from the returned slice.
func setupRooms(users []*client, count int) []string {
	if len(users) == 0 {
		return nil
	}
	creator := users[0]
	rooms := make([]string, 0, count)
	for i := 0; i < count; i++ {
		roomID, _, err := creator.createRoom(fmt.Sprintf("bench-ext-%d", i))
		if err != nil {
			fmt.Fprintf(os.Stderr, "  setupRooms: error creating room %d: %v\n", i, err)
			continue
		}
		rooms = append(rooms, roomID)
		if (i+1)%10 == 0 || i+1 == count {
			fmt.Printf("  Setup progress: %d/%d rooms\n", i+1, count)
		}
	}
	return rooms
}

// syncWithToken performs an initial /sync?timeout=0 request and returns the
// next_batch token together with the round-trip duration.
func syncWithToken(c *client) (sinceToken string, elapsed time.Duration, err error) {
	start := time.Now()
	resp, code, doErr := c.do("GET", "/_matrix/client/v3/sync?timeout=0", nil)
	elapsed = time.Since(start)
	if doErr != nil {
		return "", elapsed, doErr
	}
	if code != 200 {
		return "", elapsed, fmt.Errorf("sync failed (%d)", code)
	}
	if resp != nil {
		if nb, ok := resp["next_batch"].(string); ok {
			sinceToken = nb
		}
	}
	return sinceToken, elapsed, nil
}

// incrementalSync performs /sync?since={since}&timeout=0 and returns the
// updated next_batch token together with the round-trip duration.
func incrementalSync(c *client, since string) (newSince string, elapsed time.Duration, err error) {
	path := "/_matrix/client/v3/sync?timeout=0"
	if since != "" {
		path += "&since=" + since
	}
	start := time.Now()
	resp, code, doErr := c.do("GET", path, nil)
	elapsed = time.Since(start)
	if doErr != nil {
		return since, elapsed, doErr
	}
	if code != 200 {
		return since, elapsed, fmt.Errorf("incremental sync failed (%d)", code)
	}
	if resp != nil {
		if nb, ok := resp["next_batch"].(string); ok {
			newSince = nb
		}
	}
	if newSince == "" {
		newSince = since
	}
	return newSince, elapsed, nil
}

// sendMessage sends a single m.room.message to roomID and returns the duration.
// It uses a package-level counter to generate unique transaction IDs.
func (c *client) sendMessage(roomID, body string) (time.Duration, error) {
	txnID := fmt.Sprintf("bench-%d-%d", time.Now().UnixNano(), sendMsgCounter.Add(1))
	msgBody := map[string]interface{}{
		"msgtype": "m.text",
		"body":    body,
	}
	start := time.Now()
	_, code, err := c.do("PUT",
		"/_matrix/client/v3/rooms/"+roomID+"/send/m.room.message/"+txnID,
		msgBody,
	)
	elapsed := time.Since(start)
	if err != nil {
		return elapsed, err
	}
	if code != 200 {
		return elapsed, fmt.Errorf("sendMessage failed (%d)", code)
	}
	return elapsed, nil
}

// sendMsgCounter provides unique transaction IDs across goroutines.
var sendMsgCounter atomic.Int64

// benchIncrementalSync measures incremental /sync latency.
// It first obtains a since token for each user via syncWithToken, then sends
// 10 messages across rooms using users[0], and finally calls incrementalSync
// for every user, repeating the cycle for 10 rounds.
func benchIncrementalSync(users []*client, rooms []string) *benchResult {
	result := &benchResult{Name: "Incremental Sync"}

	if len(users) == 0 || len(rooms) == 0 {
		return result
	}

	const rounds = 10
	const msgsPerRound = 10

	// Obtain initial since tokens for all users.
	sinceTokens := make([]string, len(users))
	for i, user := range users {
		token, _, err := syncWithToken(user)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  benchIncrementalSync: initial sync error for user %d: %v\n", i, err)
		}
		sinceTokens[i] = token
	}

	sender := users[0]
	start := time.Now()

	for round := 0; round < rounds; round++ {
		// Send msgsPerRound messages spread across available rooms.
		for m := 0; m < msgsPerRound; m++ {
			roomID := rooms[m%len(rooms)]
			_, sendErr := sender.sendMessage(roomID, fmt.Sprintf("bench round %d msg %d", round, m))
			if sendErr != nil {
				fmt.Fprintf(os.Stderr, "  benchIncrementalSync: send error: %v\n", sendErr)
			}
		}

		// Measure incremental sync for each user.
		for i, user := range users {
			newSince, elapsed, syncErr := incrementalSync(user, sinceTokens[i])
			result.Count++
			if syncErr != nil {
				result.Errors++
			} else {
				result.Durations = append(result.Durations, elapsed)
				sinceTokens[i] = newSince
			}
		}
	}

	result.TotalTime = time.Since(start)
	return result
}

// benchMessageSendSequential measures sequential message sending.
// A single user sends count messages one after another to roomID.
func benchMessageSendSequential(user *client, roomID string, count int) *benchResult {
	result := &benchResult{Name: "Message Send (sequential)"}
	start := time.Now()
	for i := 0; i < count; i++ {
		elapsed, err := user.sendMessage(roomID, fmt.Sprintf("bench-msg-%d", i))
		result.Count++
		if err != nil {
			result.Errors++
		} else {
			result.Durations = append(result.Durations, elapsed)
		}
		if (i+1)%100 == 0 || i+1 == count {
			fmt.Printf("  Sequential send progress: %d/%d\n", i+1, count)
		}
	}
	result.TotalTime = time.Since(start)
	return result
}

// benchMessageSendConcurrent measures concurrent message sending.
// workers goroutines each send count/workers messages to different rooms.
func benchMessageSendConcurrent(users []*client, rooms []string, count, workers int) *benchResult {
	result := &benchResult{Name: fmt.Sprintf("Message Send (concurrent, %d workers)", workers)}

	if len(users) == 0 || len(rooms) == 0 || count == 0 || workers == 0 {
		return result
	}

	type task struct {
		idx    int
		roomID string
	}

	taskCh := make(chan task, count)
	for i := 0; i < count; i++ {
		taskCh <- task{idx: i, roomID: rooms[i%len(rooms)]}
	}
	close(taskCh)

	var mu sync.Mutex
	var wg sync.WaitGroup

	start := time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			c := users[workerID%len(users)]
			for t := range taskCh {
				elapsed, err := c.sendMessage(t.roomID, fmt.Sprintf("bench-conc-msg-%d", t.idx))
				mu.Lock()
				result.Count++
				if err != nil {
					result.Errors++
				} else {
					result.Durations = append(result.Durations, elapsed)
				}
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()
	result.TotalTime = time.Since(start)
	return result
}

// benchMixedWorkload runs a steady-state mixed workload of concurrent room
// creation, message sending, and /sync polling for the given duration.
// It returns one benchResult per operation type.
func benchMixedWorkload(users []*client, rooms []string, dur time.Duration) []*benchResult {
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()

	roomResult := &benchResult{Name: "Mixed: Room Creation"}
	msgResult := &benchResult{Name: "Mixed: Message Send"}
	syncResult := &benchResult{Name: "Mixed: Sync"}

	var mu sync.Mutex
	var wg sync.WaitGroup

	start := time.Now()

	// 2 room creator workers.
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			c := users[workerID%len(users)]
			counter := 0
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				_, elapsed, err := c.createRoom(fmt.Sprintf("mixed-room-%d-%d", workerID, counter))
				counter++
				mu.Lock()
				roomResult.Count++
				if err != nil {
					roomResult.Errors++
				} else {
					roomResult.Durations = append(roomResult.Durations, elapsed)
				}
				mu.Unlock()
			}
		}(w)
	}

	// 4 message sender workers.
	if len(rooms) > 0 {
		for w := 0; w < 4; w++ {
			wg.Add(1)
			go func(workerID int) {
				defer wg.Done()
				c := users[workerID%len(users)]
				counter := 0
				for {
					select {
					case <-ctx.Done():
						return
					default:
					}
					roomID := rooms[counter%len(rooms)]
					counter++
					elapsed, err := c.sendMessage(roomID, fmt.Sprintf("mixed-msg-%d-%d", workerID, counter))
					mu.Lock()
					msgResult.Count++
					if err != nil {
						msgResult.Errors++
					} else {
						msgResult.Durations = append(msgResult.Durations, elapsed)
					}
					mu.Unlock()
				}
			}(w)
		}
	}

	// 4 sync poller workers — each maintains its own since token.
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			c := users[workerID%len(users)]

			// Obtain an initial since token before entering the polling loop.
			since, _, err := syncWithToken(c)
			if err != nil {
				mu.Lock()
				syncResult.Count++
				syncResult.Errors++
				mu.Unlock()
				return
			}

			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				newSince, elapsed, err := incrementalSync(c, since)
				if err == nil {
					since = newSince
				}
				mu.Lock()
				syncResult.Count++
				if err != nil {
					syncResult.Errors++
				} else {
					syncResult.Durations = append(syncResult.Durations, elapsed)
				}
				mu.Unlock()
			}
		}(w)
	}

	wg.Wait()

	elapsed := time.Since(start)
	roomResult.TotalTime = elapsed
	msgResult.TotalTime = elapsed
	syncResult.TotalTime = elapsed

	return []*benchResult{roomResult, msgResult, syncResult}
}

// collectProfile fetches CPU, heap, and goroutine profiles from the pprof HTTP
// endpoint at pprofURL and writes them to outputDir.
func collectProfile(pprofURL, outputDir string) error {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	// CPU profile — 30-second blocking capture.
	cpuPath := outputDir + "/cpu.pprof"
	fmt.Println("  Collecting CPU profile (30s)...")
	if err := fetchAndSave(pprofURL+"/debug/pprof/profile?seconds=30", cpuPath); err != nil {
		return fmt.Errorf("cpu profile: %w", err)
	}

	// Heap profile.
	heapPath := outputDir + "/heap.pprof"
	fmt.Println("  Collecting heap profile...")
	if err := fetchAndSave(pprofURL+"/debug/pprof/heap", heapPath); err != nil {
		return fmt.Errorf("heap profile: %w", err)
	}

	// Goroutine dump with full stack traces.
	goroutinePath := outputDir + "/goroutine.txt"
	fmt.Println("  Collecting goroutine dump...")
	body, err := fetchBytes(pprofURL + "/debug/pprof/goroutine?debug=2")
	if err != nil {
		return fmt.Errorf("goroutine profile: %w", err)
	}
	if err := os.WriteFile(goroutinePath, body, 0o644); err != nil {
		return fmt.Errorf("write goroutine profile: %w", err)
	}

	// Parse goroutine count from the first line: "goroutine N [...]:"
	goroutineCount := parseGoroutineCount(body)
	fmt.Printf("  Goroutine count: %d\n", goroutineCount)

	return nil
}

// fetchAndSave downloads url and writes the response body to path.
func fetchAndSave(url, path string) error {
	body, err := fetchBytes(url)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

// fetchBytes issues an HTTP GET to url and returns the response body.
func fetchBytes(url string) ([]byte, error) {
	resp, err := http.Get(url) //nolint:noctx
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s returned %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body from %s: %w", url, err)
	}
	return data, nil
}

// --- TAG-002: Sliding Sync HTTP Benchmark ---

// benchSlidingSyncInitial measures the latency of initial sliding sync requests
// (no "pos" token). Returns nil if the endpoint is not available (graceful skip per REQ-S1).
func benchSlidingSyncInitial(users []*client) *benchResult {
	result := &benchResult{Name: "Sliding Sync (Initial)"}
	start := time.Now()

	reqBody := map[string]interface{}{
		"lists": map[string]interface{}{
			"all": map[string]interface{}{
				"ranges": [][]int{{0, 19}},
			},
		},
	}

	for _, c := range users {
		t0 := time.Now()
		_, status, err := c.do("POST", "/_matrix/client/unstable/org.matrix.simplified_msc3575/sync", reqBody)
		elapsed := time.Since(t0)
		result.Count++

		if err != nil {
			// Connection refused or network error — endpoint not available.
			if result.Count == 1 {
				fmt.Println("  Sliding sync endpoint not available, skipping")
				return nil
			}
			result.Errors++
			continue
		}
		if status == http.StatusNotFound {
			fmt.Println("  Sliding sync endpoint not available (404), skipping")
			return nil
		}
		if status != http.StatusOK {
			result.Errors++
			continue
		}
		result.Durations = append(result.Durations, elapsed)
	}

	result.TotalTime = time.Since(start)
	return result
}

// benchSlidingSyncIncremental measures the latency of incremental sliding sync
// requests using a "pos" token obtained from an initial request. Messages are
// sent between requests to ensure the incremental response carries new data.
func benchSlidingSyncIncremental(users []*client, rooms []string) *benchResult {
	result := &benchResult{Name: "Sliding Sync (Incremental)"}
	start := time.Now()

	reqBody := map[string]interface{}{
		"lists": map[string]interface{}{
			"all": map[string]interface{}{
				"ranges": [][]int{{0, 19}},
			},
		},
	}

	for _, c := range users {
		// Obtain initial pos token.
		respData, status, err := c.do("POST", "/_matrix/client/unstable/org.matrix.simplified_msc3575/sync", reqBody)
		if err != nil || status != http.StatusOK {
			result.Count++
			result.Errors++
			continue
		}

		pos, _ := respData["pos"].(string)
		if pos == "" {
			result.Count++
			result.Errors++
			continue
		}

		// Send a message to create new events.
		if len(rooms) > 0 {
			c.sendMessage(rooms[0], "benchmark message")
		}

		// Incremental request with pos.
		incrBody := map[string]interface{}{
			"lists": map[string]interface{}{
				"all": map[string]interface{}{
					"ranges": [][]int{{0, 19}},
				},
			},
			"pos": pos,
		}

		t0 := time.Now()
		_, status, err = c.do("POST", "/_matrix/client/unstable/org.matrix.simplified_msc3575/sync", incrBody)
		elapsed := time.Since(t0)
		result.Count++

		if err != nil || status != http.StatusOK {
			result.Errors++
			continue
		}
		result.Durations = append(result.Durations, elapsed)
	}

	result.TotalTime = time.Since(start)
	return result
}

// parseGoroutineCount counts the number of goroutine entries in a debug=2
// goroutine dump. Each goroutine starts with a line "goroutine N [state]:".
func parseGoroutineCount(data []byte) int {
	return strings.Count(string(data), "\ngoroutine ") + 1 // +1 for the first entry (no leading newline)
}

// --- TAG-006: JSON Output & Go/No-Go Report ---

// jsonBenchResult is the JSON-serialisable representation of a single benchmark run.
type jsonBenchResult struct {
	Name    string  `json:"name"`
	Count   int     `json:"count"`
	Errors  int     `json:"errors"`
	TotalMs float64 `json:"total_ms"`
	MeanMs  float64 `json:"mean_ms"`
	P50Ms   float64 `json:"p50_ms"`
	P95Ms   float64 `json:"p95_ms"`
	P99Ms   float64 `json:"p99_ms"`
	RPS     float64 `json:"rps"`
}

// jsonReport is the top-level JSON output structure.
type jsonReport struct {
	Timestamp  string            `json:"timestamp"`
	Config     jsonConfig        `json:"config"`
	Benchmarks []jsonBenchResult `json:"benchmarks"`
	GoNoGo     *goNoGoResult     `json:"go_no_go,omitempty"`
}

type jsonConfig struct {
	URL        string `json:"url"`
	Users      int    `json:"users"`
	Rooms      int    `json:"rooms"`
	Concurrent int    `json:"concurrent"`
	Duration   string `json:"duration"`
}

func benchResultToJSON(r *benchResult) jsonBenchResult {
	jr := jsonBenchResult{
		Name:   r.Name,
		Count:  r.Count,
		Errors: r.Errors,
	}
	if r.TotalTime > 0 {
		jr.TotalMs = float64(r.TotalTime.Milliseconds())
		jr.RPS = float64(len(r.Durations)) / r.TotalTime.Seconds()
	}
	if len(r.Durations) > 0 {
		jr.MeanMs = float64(r.Mean().Microseconds()) / 1000.0
		jr.P50Ms = float64(r.P(50).Microseconds()) / 1000.0
		jr.P95Ms = float64(r.P(95).Microseconds()) / 1000.0
		jr.P99Ms = float64(r.P(99).Microseconds()) / 1000.0
	}
	return jr
}

// writeJSONResults serialises all benchmark results to a JSON file.
func writeJSONResults(results []*benchResult, path string) error {
	report := jsonReport{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Config: jsonConfig{
			URL:        *baseURL,
			Users:      *numUsers,
			Rooms:      *numRooms,
			Concurrent: *concurrent,
			Duration:   duration.String(),
		},
	}
	for _, r := range results {
		if r != nil {
			report.Benchmarks = append(report.Benchmarks, benchResultToJSON(r))
		}
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal JSON: %w", err)
	}
	return os.WriteFile(path, data, 0o644)
}

// --- Go/No-Go Threshold Evaluation ---

type thresholdCriterion struct {
	Name         string  `json:"name"`
	Category     string  `json:"category"` // "hard" or "soft"
	ThresholdMs  float64 `json:"threshold_ms,omitempty"`
	ThresholdRPS float64 `json:"threshold_rps,omitempty"`
	ThresholdPct float64 `json:"threshold_pct,omitempty"`
	ActualMs     float64 `json:"actual_ms,omitempty"`
	ActualRPS    float64 `json:"actual_rps,omitempty"`
	ActualPct    float64 `json:"actual_pct,omitempty"`
	Pass         bool    `json:"pass"`
	Skipped      bool    `json:"skipped"`
}

type goNoGoResult struct {
	Verdict  string               `json:"verdict"`
	Criteria []thresholdCriterion `json:"criteria"`
}

// findResult searches for a benchResult by name substring. Returns nil if not found.
func findResult(results []*benchResult, substr string) *benchResult {
	for _, r := range results {
		if r != nil && strings.Contains(r.Name, substr) {
			return r
		}
	}
	return nil
}

// evaluateThresholds checks all Go/No-Go criteria against benchmark results.
func evaluateThresholds(results []*benchResult) *goNoGoResult {
	gng := &goNoGoResult{}

	// Helper to find results and add latency criteria.
	addLatency := func(name, benchName, category string, pct float64, thresholdMs float64) {
		c := thresholdCriterion{
			Name:        name,
			Category:    category,
			ThresholdMs: thresholdMs,
		}
		r := findResult(results, benchName)
		if r == nil || len(r.Durations) == 0 {
			c.Skipped = true
		} else {
			c.ActualMs = float64(r.P(pct).Microseconds()) / 1000.0
			c.Pass = c.ActualMs <= thresholdMs
		}
		gng.Criteria = append(gng.Criteria, c)
	}

	addRPS := func(name, benchName, category string, thresholdRPS float64) {
		c := thresholdCriterion{
			Name:         name,
			Category:     category,
			ThresholdRPS: thresholdRPS,
		}
		r := findResult(results, benchName)
		if r == nil || r.TotalTime == 0 {
			c.Skipped = true
		} else {
			c.ActualRPS = float64(len(r.Durations)) / r.TotalTime.Seconds()
			c.Pass = c.ActualRPS >= thresholdRPS
		}
		gng.Criteria = append(gng.Criteria, c)
	}

	// Hard thresholds.
	addLatency("Incremental sync P95", "Incremental", "hard", 95, 500)
	addLatency("Incremental sync P99", "Incremental", "hard", 99, 1000)
	addLatency("Message send P95", "Message Send (sequential)", "hard", 95, 500)
	addLatency("Message send P99", "Message Send (sequential)", "hard", 99, 1000)
	addRPS("Message send RPS (sequential)", "Message Send (sequential)", "hard", 5)
	addLatency("Initial sync P95", "Initial Sync", "hard", 95, 2000)
	addLatency("Room creation P95", "Sequential Room Creation", "hard", 95, 500)
	addLatency("Admin join P95", "Admin Join", "hard", 95, 500)

	// Mixed workload error rate.
	mixedErr := thresholdCriterion{
		Name:         "Mixed workload error rate",
		Category:     "hard",
		ThresholdPct: 1.0,
	}
	var totalOps, totalErrors int
	for _, r := range results {
		if r != nil && (strings.Contains(r.Name, "Mixed:") || strings.Contains(r.Name, "mixed:")) {
			totalOps += r.Count
			totalErrors += r.Errors
		}
	}
	if totalOps == 0 {
		mixedErr.Skipped = true
	} else {
		mixedErr.ActualPct = float64(totalErrors) / float64(totalOps) * 100.0
		mixedErr.Pass = mixedErr.ActualPct <= 1.0
	}
	gng.Criteria = append(gng.Criteria, mixedErr)

	// Mixed workload sustained RPS.
	mixedRPS := thresholdCriterion{
		Name:         "Mixed workload sustained RPS",
		Category:     "hard",
		ThresholdRPS: 10,
	}
	var mixedTotalDurations int
	var mixedMaxDuration time.Duration
	for _, r := range results {
		if r != nil && (strings.Contains(r.Name, "Mixed:") || strings.Contains(r.Name, "mixed:")) {
			mixedTotalDurations += len(r.Durations)
			if r.TotalTime > mixedMaxDuration {
				mixedMaxDuration = r.TotalTime
			}
		}
	}
	if mixedMaxDuration == 0 {
		mixedRPS.Skipped = true
	} else {
		mixedRPS.ActualRPS = float64(mixedTotalDurations) / mixedMaxDuration.Seconds()
		mixedRPS.Pass = mixedRPS.ActualRPS >= 10
	}
	gng.Criteria = append(gng.Criteria, mixedRPS)

	// Soft thresholds.
	addLatency("Incremental sync P50", "Incremental", "soft", 50, 100)
	addLatency("Sliding sync initial P95", "Sliding Sync (Initial)", "soft", 95, 3000)
	addLatency("Sliding sync incremental P95", "Sliding Sync (Incremental)", "soft", 95, 500)
	addRPS("Message send RPS (concurrent)", "Message Send (concurrent", "soft", 20)

	// Determine verdict.
	hardFail := false
	softPass := 0
	softTotal := 0
	for _, c := range gng.Criteria {
		if c.Skipped {
			continue
		}
		if c.Category == "hard" && !c.Pass {
			hardFail = true
		}
		if c.Category == "soft" {
			softTotal++
			if c.Pass {
				softPass++
			}
		}
	}

	if hardFail {
		gng.Verdict = "NO-GO"
	} else if softTotal > 0 && softPass >= softTotal {
		gng.Verdict = "GO"
	} else {
		gng.Verdict = "CONDITIONAL"
	}

	return gng
}

// generateReport prints the Go/No-Go report to stdout and optionally saves to file.
func generateReport(results []*benchResult, baselinePath string) {
	gng := evaluateThresholds(results)

	fmt.Println("\n" + strings.Repeat("=", 72))
	fmt.Println("GO/NO-GO REPORT")
	fmt.Println(strings.Repeat("=", 72))
	fmt.Printf("%-40s  %10s  %10s  %6s\n", "Criterion", "Actual", "Threshold", "Result")
	fmt.Println(strings.Repeat("-", 72))

	for _, c := range gng.Criteria {
		result := "PASS"
		if c.Skipped {
			result = "SKIP"
		} else if !c.Pass {
			result = "FAIL"
		}

		var actual, threshold string
		switch {
		case c.ThresholdMs > 0:
			threshold = fmt.Sprintf("< %.0fms", c.ThresholdMs)
			actual = fmt.Sprintf("%.1fms", c.ActualMs)
		case c.ThresholdRPS > 0:
			threshold = fmt.Sprintf("> %.0f rps", c.ThresholdRPS)
			actual = fmt.Sprintf("%.1f rps", c.ActualRPS)
		case c.ThresholdPct > 0:
			threshold = fmt.Sprintf("< %.1f%%", c.ThresholdPct)
			actual = fmt.Sprintf("%.2f%%", c.ActualPct)
		}

		if c.Skipped {
			actual = "N/A"
		}

		fmt.Printf("%-40s  %10s  %10s  %6s\n", c.Name, actual, threshold, result)
	}

	fmt.Println(strings.Repeat("-", 72))

	// Synapse baseline comparison.
	if baselinePath != "" {
		data, err := os.ReadFile(baselinePath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  Warning: could not read baseline %s: %v\n", baselinePath, err)
		} else {
			var baseline jsonReport
			if err := json.Unmarshal(data, &baseline); err != nil {
				fmt.Fprintf(os.Stderr, "  Warning: could not parse baseline: %v\n", err)
			} else {
				fmt.Println("\nSYNAPSE BASELINE COMPARISON")
				fmt.Println(strings.Repeat("-", 72))
				fmt.Printf("%-35s  %10s  %10s  %12s\n", "Benchmark", "Dendrite", "Synapse", "Comparison")
				fmt.Println(strings.Repeat("-", 72))
				for _, br := range gng.Criteria {
					if br.Skipped || br.ThresholdMs == 0 {
						continue
					}
					// Find matching baseline benchmark.
					for _, bb := range baseline.Benchmarks {
						if strings.Contains(br.Name, bb.Name) || strings.Contains(bb.Name, strings.Split(br.Name, " ")[0]) {
							if bb.P95Ms > 0 {
								ratio := br.ActualMs / bb.P95Ms * 100
								comparison := fmt.Sprintf("%.0f%% faster", 100-ratio)
								if ratio > 100 {
									comparison = fmt.Sprintf("%.0f%% slower", ratio-100)
								}
								fmt.Printf("%-35s  %8.1fms  %8.1fms  %12s\n",
									br.Name, br.ActualMs, bb.P95Ms, comparison)
							}
							break
						}
					}
				}
			}
		}
	}

	fmt.Println(strings.Repeat("=", 72))
	switch gng.Verdict {
	case "GO":
		fmt.Println("VERDICT: GO -- All hard thresholds pass, sufficient soft thresholds pass")
	case "CONDITIONAL":
		fmt.Println("VERDICT: CONDITIONAL -- Hard thresholds pass, but soft thresholds need improvement")
	case "NO-GO":
		fmt.Println("VERDICT: NO-GO -- One or more hard thresholds failed")
	}
	fmt.Println(strings.Repeat("=", 72))

	// Save report to file.
	reportPath := "benchmark/report.txt"
	if err := os.MkdirAll("benchmark", 0o755); err == nil {
		// Build report content (reuse the criterion data).
		var sb strings.Builder
		sb.WriteString("Go/No-Go Report\n")
		sb.WriteString(fmt.Sprintf("Generated: %s\n", time.Now().UTC().Format(time.RFC3339)))
		sb.WriteString(fmt.Sprintf("Verdict: %s\n\n", gng.Verdict))
		for _, c := range gng.Criteria {
			status := "PASS"
			if c.Skipped {
				status = "SKIP"
			} else if !c.Pass {
				status = "FAIL"
			}
			sb.WriteString(fmt.Sprintf("[%s] %s: %s\n", status, c.Category, c.Name))
		}
		_ = os.WriteFile(reportPath, []byte(sb.String()), 0o644)
		fmt.Printf("\nReport saved to %s\n", reportPath)
	}
}
