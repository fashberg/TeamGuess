package game

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func dur(ms int) *time.Duration {
	d := time.Duration(ms) * time.Millisecond
	return &d
}

// score = clamp(client, server − rtt − 300 ms, server); without client time = server.
func TestScoreElapsed(t *testing.T) {
	ms := time.Millisecond
	cases := []struct {
		name        string
		server, rtt time.Duration
		client      *time.Duration
		want        time.Duration
	}{
		{"ohne Client-Zeit", 2500 * ms, 200 * ms, nil, 2500 * ms},
		{"Client innerhalb", 2500 * ms, 200 * ms, dur(2300), 2300 * ms},
		{"Client zu klein → untere Grenze", 2500 * ms, 200 * ms, dur(500), 2000 * ms},
		{"Client größer als Server → Server", 2500 * ms, 200 * ms, dur(4000), 2500 * ms},
		{"ohne RTT nur 300 ms Toleranz", 2500 * ms, 0, dur(1000), 2200 * ms},
		{"untere Grenze nie negativ", 200 * ms, 400 * ms, dur(0), 0},
		{"negative Serverzeit → 0", -50 * ms, 0, nil, 0},
	}
	for _, c := range cases {
		if got := ScoreElapsed(c.server, c.client, c.rtt); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestClampRTT(t *testing.T) {
	for in, want := range map[int]time.Duration{-5: 0, 0: 0, 120: 120 * time.Millisecond, 1500: RTTMax, 9000: RTTMax} {
		if got := ClampRTT(in); got != want {
			t.Errorf("ClampRTT(%d) = %v, want %v", in, got, want)
		}
	}
}

// Speed bonus (×2) only from 400 ms answer time and 300 ms server time since display; otherwise base points only.
func TestFairPointsFloors(t *testing.T) {
	ms := time.Millisecond
	base, full := PointsDetail(2, 0, time.Second) // ×2
	if full != base {
		t.Fatalf("Vorbedingung: ×2 erwartet, got base %d speed %d", base, full)
	}
	cases := []struct {
		name          string
		score, server time.Duration
		wantSpeed     int
	}{
		{"normal schnell", 1200 * ms, 1300 * ms, full},
		{"genau 400/300", 400 * ms, 300 * ms, full},
		{"score < 400 ms", 399 * ms, 900 * ms, 0},
		{"server < 300 ms", 450 * ms, 299 * ms, 0},
		{"beides zu schnell", 100 * ms, 120 * ms, 0},
	}
	for _, c := range cases {
		b, sp := FairPointsDetail(2, 0, c.score, c.server)
		if b != base || sp != c.wantSpeed {
			t.Errorf("%s: base %d speed %d, want %d/%d", c.name, b, sp, base, c.wantSpeed)
		}
	}
	// slow answers keep their time penalty (floors only apply to the bonus)
	if _, sp := FairPointsDetail(2, 0, 30*time.Second, 30*time.Second); sp >= 0 {
		t.Errorf("Zeitabzug erwartet, got %d", sp)
	}
}

func TestAnswerTiming(t *testing.T) {
	issued := time.Now().Add(-10 * time.Second)
	shown := issued.Add(2 * time.Second)
	now := shown.Add(3 * time.Second)
	ms := func(v int) *int { return &v }

	// without display confirmation: time from issue, ack_missing
	server, score, rtt, tm := answerTiming(store.Instance{IssuedAt: issued}, AnswerOpts{}, nil, now)
	if server != 5*time.Second || score != server || rtt != nil || !tm.AckMissing || tm.ClientMs != nil || *tm.ScoreMs != 5000 {
		t.Errorf("ohne Ack: server %v score %v rtt %v tm %+v", server, score, rtt, tm)
	}
	// with confirmation + client time: time from display, client time within [server − rtt − 300, server]
	inst := store.Instance{IssuedAt: issued, ShownAt: &shown}
	server, score, rtt, tm = answerTiming(inst, AnswerOpts{ClientElapsedMs: ms(2600), RTTMs: ms(250)}, nil, now)
	if server != 3*time.Second || score != 2600*time.Millisecond || *rtt != 250*time.Millisecond || tm.AckMissing || *tm.ClientMs != 2600 || *tm.ScoreMs != 2600 {
		t.Errorf("mit Ack: server %v score %v rtt %v tm %+v", server, score, rtt, tm)
	}
	// cheated client time → lower bound (stored RTT 100 ms is smaller than the reported one)
	_, score, _, _ = answerTiming(inst, AnswerOpts{ClientElapsedMs: ms(10), RTTMs: ms(1500)}, dur(100), now)
	if score != 2600*time.Millisecond {
		t.Errorf("Untergrenze: got %v, want 2.6s", score)
	}
	// reported RTT larger than issue → confirmation is impossible: capped to shown − issued
	quick := issued.Add(80 * time.Millisecond)
	_, _, rtt, _ = answerTiming(store.Instance{IssuedAt: issued, ShownAt: &quick}, AnswerOpts{RTTMs: ms(1200)}, nil, now)
	if *rtt != 80*time.Millisecond {
		t.Errorf("RTT-Schranke: got %v", *rtt)
	}
}

func TestClientPayloadHidesKeys(t *testing.T) {
	id := uuid.New()
	subject := uuid.New()
	p := store.InstancePayload{Image: "t/photos/" + subject.String() + "-ab.jpg", Options: []store.PayloadOption{
		{De: "A", Image: "t/photos/" + uuid.NewString() + ".jpg"}, {De: "B"}, {De: "C", Image: "t/photos/x.jpg"}, {De: "D"}}}
	out := clientPayload(id, p)
	if out.Image != "q/"+id.String()+"/0" || out.Options[0].Image != "q/"+id.String()+"/1" || out.Options[1].Image != "" ||
		out.Options[2].Image != "q/"+id.String()+"/3" {
		t.Fatalf("Handles falsch: %+v", out)
	}
	for _, o := range out.Options {
		if strings.Contains(o.Image, "photos") {
			t.Fatalf("Schlüssel durchgesickert: %q", o.Image)
		}
	}
	if !strings.Contains(p.Options[0].Image, "photos") {
		t.Fatal("Original-Payload darf nicht verändert werden")
	}
}

func TestShuffleOptionsKeepsCorrect(t *testing.T) {
	p := store.StoredPayload{InstancePayload: store.InstancePayload{Options: []store.PayloadOption{{De: "richtig"}, {De: "b"}, {De: "c"}, {De: "d"}}}}
	seen := map[int]bool{}
	for i := 0; i < 200; i++ {
		out, c := shuffleOptions(p, 0)
		if out.Options[c].De != "richtig" || len(out.Options) != 4 {
			t.Fatalf("richtige Antwort verloren: %+v idx %d", out.Options, c)
		}
		seen[c] = true
	}
	if len(seen) < 4 {
		t.Errorf("Position der richtigen Antwort wird nicht gemischt: %v", seen)
	}
	if p.Options[0].De != "richtig" {
		t.Error("eingefrorener Payload verändert")
	}
}
