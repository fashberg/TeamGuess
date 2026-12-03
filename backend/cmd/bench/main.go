// Load test: N simulated players (dev login) click "like crazy" through the app for a fixed duration
// and measure latency per endpoint. Postgres locks and active queries are monitored in parallel.
//
//	go run ./cmd/bench -users 50 -duration 60s -base http://localhost:8080 -tenant demo
//
// Only use against local/test instances with DEV_AUTH=true.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type sample struct {
	endpoint string
	dur      time.Duration
	status   int
	err      bool
	at       time.Time
}

type recorder struct {
	mu      sync.Mutex
	samples []sample
}

func (r *recorder) add(s sample) {
	s.at = time.Now()
	r.mu.Lock()
	r.samples = append(r.samples, s)
	r.mu.Unlock()
}

// transport: dedicated keep-alive connections per client (the default transport keeps only 2 per host open –
// against prod that would mean constant new TLS handshakes and skewed latencies).
var transport = &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConns: 2000, MaxIdleConnsPerHost: 2000,
	IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ForceAttemptHTTP2: true}

// loadtestToken: load test against prod (tenant "loadtest", server with LOADTEST_TOKEN) instead of DEV_AUTH.
var loadtestToken string

type client struct {
	http *http.Client
	base string
	rec  *recorder
}

func (c *client) do(ctx context.Context, name, method, path string, body any, out any) int {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if loadtestToken != "" {
		req.Header.Set("X-Loadtest-Token", loadtestToken)
	}
	start := time.Now()
	res, err := c.http.Do(req)
	d := time.Since(start)
	if err != nil {
		if ctx.Err() == nil {
			c.rec.add(sample{endpoint: name, dur: d, err: true})
		}
		return 0
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	c.rec.add(sample{endpoint: name, dur: d, status: res.StatusCode, err: res.StatusCode >= 500})
	if out != nil && res.StatusCode < 300 {
		_ = json.Unmarshal(data, out)
	}
	return res.StatusCode
}

type question struct {
	ID      string `json:"id"`
	Options []struct {
		De string `json:"de"`
	} `json:"options"`
}

// play simulates a person: fetch a question, answer quickly (rarely skip), and in between
// home page, leaderboard, question of the day, profile, people search.
func play(ctx context.Context, c *client) {
	rng := rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	for ctx.Err() == nil {
		switch r := rng.IntN(100); {
		case r < 55:
			var q question
			if c.do(ctx, "GET /game/next", "GET", "/api/game/next", nil, &q) == 200 && q.ID != "" {
				time.Sleep(time.Duration(50+rng.IntN(250)) * time.Millisecond) // "clicks like crazy"
				if rng.IntN(10) == 0 {
					c.do(ctx, "POST /game/skip", "POST", "/api/game/skip", map[string]string{"id": q.ID}, nil)
				} else {
					c.do(ctx, "POST /game/answer", "POST", "/api/game/answer", map[string]any{"id": q.ID, "choice": rng.IntN(max(len(q.Options), 1))}, nil)
				}
			}
		case r < 70:
			c.do(ctx, "GET /me", "GET", "/api/me", nil, nil)
		case r < 80:
			period := []string{"week", "all"}[rng.IntN(2)]
			c.do(ctx, "GET /leaderboard", "GET", "/api/leaderboard?period="+period, nil, nil)
		case r < 87:
			c.do(ctx, "GET /game/qotd", "GET", "/api/game/qotd", nil, nil)
		case r < 93:
			c.do(ctx, "GET /directory/random", "GET", "/api/directory/random", nil, nil)
		default:
			c.do(ctx, "GET /my-questions", "GET", "/api/questions/mine", nil, nil)
		}
		time.Sleep(time.Duration(rng.IntN(150)) * time.Millisecond)
	}
}

func login(base, tenant string, userID string, rec *recorder) (*client, error) {
	jar, _ := cookiejar.New(nil)
	c := &client{http: &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: transport}, base: base, rec: rec}
	if st := c.do(context.Background(), "POST /auth/dev/login", "POST", "/api/auth/dev/login",
		map[string]string{"tenant": tenant, "userId": userID}, nil); st != 200 {
		return nil, fmt.Errorf("dev login %s: HTTP %d", userID, st)
	}
	return c, nil
}

// pgWatch monitors waiting locks and active queries every second (via docker compose psql).
type pgStats struct {
	maxLockWaits, maxActive, polls int
	lockSamples                    []string
}

func pgWatch(ctx context.Context, dir string, st *pgStats) {
	query := `SELECT
  (SELECT count(*) FROM pg_locks WHERE NOT granted),
  (SELECT count(*) FROM pg_stat_activity WHERE state='active' AND datname=current_database()),
  coalesce((SELECT string_agg(left(regexp_replace(a.query,'\s+',' ','g'),120)||' ['||coalesce(a.wait_event_type,'')||':'||coalesce(a.wait_event,'')||']',' || ')
   FROM pg_stat_activity a WHERE a.wait_event_type='Lock'),'')`
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cmd := exec.Command("docker", "compose", "exec", "-T", "postgres", "psql", "-U", "teamguess", "-d", "teamguess", "-tA", "-F", "\t", "-c", query)
			cmd.Dir = dir
			out, err := cmd.Output()
			if err != nil {
				continue
			}
			parts := strings.SplitN(strings.TrimSpace(string(out)), "\t", 3)
			if len(parts) < 2 {
				continue
			}
			var waits, active int
			fmt.Sscan(parts[0], &waits)
			fmt.Sscan(parts[1], &active)
			st.polls++
			st.maxLockWaits = max(st.maxLockWaits, waits)
			st.maxActive = max(st.maxActive, active)
			if len(parts) == 3 && parts[2] != "" && len(st.lockSamples) < 20 {
				st.lockSamples = append(st.lockSamples, parts[2])
			}
		}
	}
}

func pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	return d[min(len(d)-1, int(float64(len(d))*p))]
}

func main() {
	users := flag.Int("users", 50, "gleichzeitige Spieler:innen")
	duration := flag.Duration("duration", 60*time.Second, "Dauer")
	base := flag.String("base", "http://localhost:8080", "API-Basis-URL")
	tenant := flag.String("tenant", "demo", "Mandant (Slug, DEV_AUTH)")
	flag.StringVar(&loadtestToken, "token", os.Getenv("LOADTEST_TOKEN"), "Lasttest-Token (Prod, Mandant loadtest); Standard: $LOADTEST_TOKEN")
	offset := flag.Int("offset", 0, "erste N Nutzer:innen überspringen (frische Konten, z.B. nach Level-Sperre)")
	composeDir := flag.String("compose", "..", "Verzeichnis mit docker-compose.yml (für Postgres-Beobachtung, leer = aus)")
	flag.Parse()

	// Collect different players from the dev directory (max. 30 hits per search)
	seen := map[string]bool{}
	var ids []string
	for _, q := range strings.Split(" a e i o u n r s l t m k b", " ") { // first all (limit), then searches as fallback
		if len(ids) >= *users {
			break
		}
		req, _ := http.NewRequest("GET", *base+"/api/auth/dev/users?limit=1000&offset="+strconv.Itoa(*offset)+"&tenant="+*tenant+"&q="+q, nil)
		if loadtestToken != "" {
			req.Header.Set("X-Loadtest-Token", loadtestToken)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			fmt.Fprintln(os.Stderr, "dev users:", err)
			os.Exit(1)
		}
		var list struct {
			Users []struct {
				ID   string `json:"id"`
				Role string `json:"role"`
			} `json:"users"`
		}
		_ = json.NewDecoder(res.Body).Decode(&list)
		res.Body.Close()
		for _, u := range list.Users {
			if !seen[u.ID] && u.Role != "super_admin" && u.Role != "tenant_admin" {
				seen[u.ID] = true
				ids = append(ids, u.ID)
			}
		}
	}
	if len(ids) == 0 {
		fmt.Fprintln(os.Stderr, "keine Nutzer:innen gefunden (DEV_AUTH aktiv?)")
		os.Exit(1)
	}
	if len(ids) < *users {
		fmt.Fprintf(os.Stderr, "nur %d verschiedene Nutzer:innen – einige spielen doppelt\n", len(ids))
	}

	rec := &recorder{}
	clients := make([]*client, 0, *users)
	for i := 0; i < *users; i++ {
		c, err := login(*base, *tenant, ids[i%len(ids)], rec)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		clients = append(clients, c)
	}
	rec.samples = nil // don't count logins

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	var pg pgStats
	if *composeDir != "" {
		go pgWatch(ctx, *composeDir, &pg)
	}
	fmt.Printf("Starte %d Spieler:innen für %s gegen %s …\n", *users, *duration, *base)
	var wg sync.WaitGroup
	for _, c := range clients {
		wg.Add(1)
		go func(c *client) { defer wg.Done(); play(ctx, c) }(c)
	}
	wg.Wait()
	// Slow requests (> 1 s) per second since start – shows whether outliers cluster (stall) or are spread out
	slow := map[int]int{}
	t0 := time.Now().Add(-*duration)
	for _, sm := range rec.samples {
		if sm.dur > time.Second {
			slow[int(sm.at.Sub(t0).Seconds())]++
		}
	}
	if len(slow) > 0 {
		secs := make([]int, 0, len(slow))
		for k := range slow {
			secs = append(secs, k)
		}
		sort.Ints(secs)
		fmt.Print("Anfragen > 1 s nach Sekunde: ")
		for _, k := range secs {
			fmt.Printf("%ds×%d ", k, slow[k])
		}
		fmt.Println()
	}

	// Evaluation per endpoint
	by := map[string][]sample{}
	for _, s := range rec.samples {
		by[s.endpoint] = append(by[s.endpoint], s)
	}
	names := make([]string, 0, len(by))
	for n := range by {
		names = append(names, n)
	}
	sort.Strings(names)
	total, errs := 0, 0
	fmt.Printf("\n%-22s %7s %7s %8s %8s %8s %8s %s\n", "Endpunkt", "Anzahl", "Fehler", "p50", "p95", "p99", "max", "Status")
	for _, n := range names {
		ss := by[n]
		var d []time.Duration
		codes := map[int]int{}
		e := 0
		for _, s := range ss {
			d = append(d, s.dur)
			codes[s.status]++
			if s.err {
				e++
			}
		}
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		var cs []string
		for code, cnt := range codes {
			cs = append(cs, fmt.Sprintf("%d×%d", code, cnt))
		}
		sort.Strings(cs)
		total += len(ss)
		errs += e
		fmt.Printf("%-22s %7d %7d %8s %8s %8s %8s %s\n", n, len(ss), e, pct(d, .5).Round(time.Millisecond),
			pct(d, .95).Round(time.Millisecond), pct(d, .99).Round(time.Millisecond), d[len(d)-1].Round(time.Millisecond), strings.Join(cs, " "))
		// Mixed statuses (e.g. fast 403 "questions_required"): percentiles of successful requests only
		if ok := codes[200]; ok > 0 && ok < len(ss) {
			var d2 []time.Duration
			for _, s := range ss {
				if s.status == 200 {
					d2 = append(d2, s.dur)
				}
			}
			sort.Slice(d2, func(i, j int) bool { return d2[i] < d2[j] })
			fmt.Printf("%-22s %7d %7s %8s %8s %8s %8s\n", "  nur 200", len(d2), "", pct(d2, .5).Round(time.Millisecond),
				pct(d2, .95).Round(time.Millisecond), pct(d2, .99).Round(time.Millisecond), d2[len(d2)-1].Round(time.Millisecond))
		}
	}
	fmt.Printf("\nGesamt: %d Requests in %s (%.0f req/s), Serverfehler/Timeouts: %d\n", total, *duration, float64(total)/duration.Seconds(), errs)
	if *composeDir != "" {
		fmt.Printf("Postgres: max. wartende Sperren %d, max. aktive Abfragen %d (%d Messungen)\n", pg.maxLockWaits, pg.maxActive, pg.polls)
		for _, l := range pg.lockSamples {
			fmt.Println("  Lock-Wartende:", l)
		}
	}
}
