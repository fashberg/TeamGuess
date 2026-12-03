package api

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// sessionFor: session cookie for a person (without login flow).
func (e *manualEnv) sessionFor(tn store.Tenant, id uuid.UUID, role string) *mtResp {
	e.t.Helper()
	w := httptest.NewRecorder()
	if err := e.s.Sessions.Create(context.Background(), w, auth.Principal{UserID: id, TenantID: tn.ID, Role: role, LoginAt: time.Now().Unix()}); err != nil {
		e.t.Fatal(err)
	}
	if store.IsStaffRole(role) { // tests administer right away (admin_mode.go); playerSession-style tests switch it off
		if err := e.s.setAdminMode(context.Background(), id, true); err != nil {
			e.t.Fatal(err)
		}
	}
	return &mtResp{cookies: w.Result().Cookies()}
}

func (e *manualEnv) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.s.DB.Sys.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// seedKnowledge: player knows other (face) and has points.
func (e *manualEnv) seedKnowledge(tn store.Tenant, player, other uuid.UUID) {
	e.t.Helper()
	ctx := context.Background()
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		if _, err := store.RecordKnowledge(ctx, tx, tn.ID, player, other, "face", "correct", game.MasteryStreak); err != nil {
			return err
		}
		if _, err := store.GetStatsForUpdate(ctx, tx, player, tn.ID); err != nil {
			return err
		}
		return store.AddPoints(ctx, tx, tn.ID, player, 10, "answer")
	}); err != nil {
		e.t.Fatal(err)
	}
}

// Turning off the learning trainer deletes learning progress, opt-out deletes all game data; tenant off deletes everything of the tenant.
func TestLearnTrainerSettingsAndOptOut(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "corp.test")
	a := e.user(tn, "a."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	b := e.user(tn, "b."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	admin := e.user(tn, "adm."+uuid.NewString()[:6]+"@corp.test", store.RoleSuperAdmin)
	e.seedKnowledge(tn, a, b)
	e.seedKnowledge(tn, b, a)
	ca := mtSession(t, *e.sessionFor(tn, a, store.RolePlayer))
	base := map[string]any{"locale": "auto", "theme": "system", "notifications": true, "audio": "all"}

	// Settings without learnTrainer leave the toggle (and the data) unchanged
	if r := e.do("PUT", "/api/settings", base, ca); r.code != 200 || r.body["learnTrainer"] != true {
		t.Fatalf("put settings: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM player_knowledge WHERE user_id=$1`, a); n != 1 {
		t.Fatalf("knowledge must stay: %d", n)
	}
	if r := e.do("GET", "/api/me", nil, ca); r.code != 200 || r.body["learnTrainer"].(map[string]any)["active"] != true {
		t.Fatalf("me: %v", r.body["learnTrainer"])
	}
	off := map[string]any{"learnTrainer": false}
	for k, v := range base {
		off[k] = v
	}
	if r := e.do("PUT", "/api/settings", off, ca); r.code != 200 || r.body["learnTrainer"] != false {
		t.Fatalf("disable trainer: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM player_knowledge WHERE user_id=$1`, a); n != 0 {
		t.Fatalf("disabling must delete knowledge: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM player_knowledge WHERE user_id=$1`, b); n != 1 {
		t.Fatal("other player's knowledge must stay")
	}
	if r := e.do("GET", "/api/me/knowledge", nil, ca); r.code != 200 || r.body["active"] != false || r.body["tenantEnabled"] != true {
		t.Fatalf("knowledge summary: %v", r.body)
	}

	// Own questions of a: active, under review, rejected – opt-out disables the first two, opt-in restores them
	qStatus := func(status string) uuid.UUID {
		var id uuid.UUID
		if err := e.s.DB.Sys.QueryRow(context.Background(), `INSERT INTO questions (tenant_id, creator_id, category, target, source_lang, text_de, options, status)
			VALUES ($1,$2,'personal','person','de','Frage?','[]',$3) RETURNING id`, tn.ID, a, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	qActive, qPending, qRejected := qStatus("active"), qStatus("pending"), qStatus("rejected")
	status := func(id uuid.UUID) string {
		var st string
		if err := e.s.DB.Sys.QueryRow(context.Background(), `SELECT status FROM questions WHERE id=$1`, id).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}

	// Opt-out → all game data of a gone (incl. b's knowledge about a), b keeps his points
	optOut := map[string]any{"userOptOut": true}
	for k, v := range base {
		optOut[k] = v
	}
	if r := e.do("PUT", "/api/settings", optOut, ca); r.code != 200 {
		t.Fatalf("opt-out: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT (SELECT count(*) FROM player_stats WHERE user_id=$1) + (SELECT count(*) FROM points_ledger WHERE user_id=$1)
		+ (SELECT count(*) FROM player_knowledge WHERE user_id=$1 OR subject_id=$1)`, a); n != 0 {
		t.Fatalf("opt-out left %d rows", n)
	}
	if n := e.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1`, b); n != 1 {
		t.Fatal("other player's points must stay")
	}
	if status(qActive) != "deactivated" || status(qPending) != "deactivated" || status(qRejected) != "rejected" {
		t.Fatalf("opt-out questions: %s %s %s", status(qActive), status(qPending), status(qRejected))
	}
	optIn := map[string]any{"userOptOut": false}
	for k, v := range base {
		optIn[k] = v
	}
	if r := e.do("PUT", "/api/settings", optIn, ca); r.code != 200 {
		t.Fatalf("opt-in: %d %v", r.code, r.body)
	}
	if status(qActive) != "active" || status(qPending) != "pending" || status(qRejected) != "rejected" {
		t.Fatalf("opt-in must restore: %s %s %s", status(qActive), status(qPending), status(qRejected))
	}

	// Admin opt-out deletes as well
	e.seedKnowledge(tn, b, admin)
	cadm := mtSession(t, *e.sessionFor(tn, admin, store.RoleSuperAdmin))
	if r := e.do("PATCH", "/api/admin/users/"+b.String(), map[string]any{"adminOptOut": true}, cadm); r.code != 200 {
		t.Fatalf("admin opt-out: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM points_ledger WHERE user_id=$1`, b); n != 0 {
		t.Fatalf("admin opt-out left %d ledger rows", n)
	}
	// Admin opt-out of a (a has opted in themselves) → questions off; admin opt-in → active again
	if r := e.do("PATCH", "/api/admin/users/"+a.String(), map[string]any{"adminOptOut": true}, cadm); r.code != 200 || status(qActive) != "deactivated" {
		t.Fatalf("admin opt-out a: %d %s", r.code, status(qActive))
	}
	if r := e.do("PATCH", "/api/admin/users/"+a.String(), map[string]any{"adminOptOut": false}, cadm); r.code != 200 || status(qActive) != "active" {
		t.Fatalf("admin opt-in a: %d %s", r.code, status(qActive))
	}

	// Tenant disables the trainer → all of the tenant's learning trainer data deleted
	c := e.user(tn, "c."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	e.seedKnowledge(tn, c, admin)
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "slug": tn.Slug,
		"emailDomains": tn.EmailDomains, "status": tn.Status, "settings": map[string]any{"learnTrainer": false}}, cadm); r.code != 200 {
		t.Fatalf("tenant update: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM player_knowledge WHERE tenant_id=$1`, tn.ID); n != 0 {
		t.Fatalf("tenant disable left %d rows", n)
	}
	got, _ := store.GetTenant(context.Background(), e.s.DB.Sys, tn.ID)
	if got.Settings.LearnTrainerEnabled() || got.Settings.AuthMode != store.AuthManual {
		t.Fatalf("settings not merged: %+v", got.Settings)
	}
}
