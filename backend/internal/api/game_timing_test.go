package api

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Image handles, display confirmation, result reload and rate limit for /game/next over HTTP.
func TestGameTimingEndpoints(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false, "corp.test")
	a := e.user(tn, "a."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	b := e.user(tn, "b."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	ca := mtSession(t, mtResp{cookies: e.sessionFor(tn, a, store.RolePlayer).cookies})
	cb := mtSession(t, mtResp{cookies: e.sessionFor(tn, b, store.RolePlayer).cookies})

	photo := tn.ID.String() + "/photos/" + b.String() + ".jpg"
	if err := e.s.Storage.Put(ctx, photo, []byte("jpeg-bytes"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		var err error
		id, err = store.InsertInstance(ctx, tx, store.NewInstance{TenantID: tn.ID, UserID: a, Kind: "personalized",
			Payload: store.StoredPayload{InstancePayload: store.InstancePayload{Kind: "personalized", TextDe: "Wer ist das?", Image: photo,
				Options: []store.PayloadOption{{De: "B"}, {De: "C"}, {De: "D"}, {De: "E"}}}},
			CorrectIndex: 0, Difficulty: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	handle := "/api/media/q/" + id.String() + "/0"
	if r := e.do("GET", handle, nil, ca); r.code != 200 {
		t.Fatalf("Handle als Besitzer:in: %d", r.code)
	}
	if r := e.do("GET", handle, nil, cb); r.code != 404 {
		t.Errorf("Handle als andere Person: %d", r.code)
	}
	if r := e.do("GET", "/api/media/q/"+id.String()+"/1", nil, ca); r.code != 404 {
		t.Errorf("Antwort ohne Bild: %d", r.code)
	}
	if r := e.do("GET", "/api/media/q/kaputt/0", nil, ca); r.code != 404 {
		t.Errorf("ungültiges Handle: %d", r.code)
	}

	// Confirm display (foreign: nothing set), answer, repeat → 409, reload result
	if r := e.do("POST", "/api/game/shown", map[string]any{"id": id}, cb); r.code != 200 || r.body["set"] != false {
		t.Errorf("fremde Bestätigung: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/game/shown", map[string]any{"id": id}, ca); r.code != 200 || r.body["set"] != true {
		t.Errorf("Bestätigung: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/game/shown", map[string]any{}, ca); r.code != 400 {
		t.Errorf("Bestätigung ohne id: %d", r.code)
	}
	if r := e.do("GET", "/api/game/instance/"+id.String(), nil, ca); r.code != 404 || r.body["error"] != "not_answered" {
		t.Errorf("offene Frage nachladen: %d %v", r.code, r.body)
	}
	body := map[string]any{"id": id, "choice": 0, "clientElapsedMs": 1500, "rttMs": 80}
	first := e.do("POST", "/api/game/answer", body, ca)
	if first.code != 200 || first.body["correct"] != true {
		t.Fatalf("Antwort: %d %v", first.code, first.body)
	}
	if r := e.do("POST", "/api/game/answer", body, ca); r.code != 409 || r.body["error"] != "already_answered" {
		t.Errorf("Wiederholung: %d %v", r.code, r.body)
	}
	got := e.do("GET", "/api/game/instance/"+id.String(), nil, ca)
	if got.code != 200 || got.body["correct"] != true || got.body["points"] != first.body["points"] || got.body["recovered"] != true {
		t.Errorf("Ergebnis nachladen: %d %v (Antwort %v)", got.code, got.body, first.body)
	}
	if r := e.do("GET", "/api/game/instance/"+id.String(), nil, cb); r.code != 404 {
		t.Errorf("fremdes Ergebnis: %d", r.code)
	}
	if n := e.count(`SELECT count(*) FROM question_instances WHERE id=$1 AND client_elapsed_ms=1500 AND NOT ack_missing AND score_ms IS NOT NULL`, id); n != 1 {
		t.Error("Zeitspalten nicht gespeichert")
	}
	// After answering, the image stays reachable for the result view
	if r := e.do("GET", handle, nil, ca); r.code != 200 {
		t.Errorf("Handle nach der Antwort: %d", r.code)
	}

	// /game/next: at most one request per 1.2 s
	e.do("GET", "/api/game/next", nil, ca) // empty tenant → no_question, still counts
	r := e.do("GET", "/api/game/next", nil, ca)
	if r.code != 429 || r.body["error"] != "too_fast" || r.body["retryAfterMs"] == nil {
		t.Errorf("zweite Anfrage sofort: %d %v", r.code, r.body)
	}
}
