package game_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

func (env *trainerEnv) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := env.d.Sys.Exec(env.ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (env *trainerEnv) stats(t *testing.T, user uuid.UUID) store.PlayerStats {
	t.Helper()
	var st store.PlayerStats
	if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		var err error
		st, err = store.GetStats(env.ctx, tx, user)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return st
}

func (env *trainerEnv) correctIndex(t *testing.T, id uuid.UUID) int {
	t.Helper()
	return env.count(t, `SELECT correct_index FROM question_instances WHERE id=$1`, id)
}

// Display confirmation: only own, open questions, once, at most issued_at + 5 s; timing columns are stored.
func TestShownAckAndTimingColumns(t *testing.T) {
	env := newTrainerEnv(t, 8)
	user, other := env.users[0], env.users[1]
	q, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	if q.RemainingMs <= 55_000 || q.RemainingMs > 60_000 || q.ShownElapsedMs != nil {
		t.Errorf("remainingMs %d, shownElapsedMs %v", q.RemainingMs, q.ShownElapsedMs)
	}
	if set, err := env.eng.Shown(env.ctx, env.tenant, other, q.ID); err != nil || set {
		t.Fatalf("fremde Bestätigung: set=%v err=%v", set, err)
	}
	if set, err := env.eng.Shown(env.ctx, env.tenant, user, q.ID); err != nil || !set {
		t.Fatalf("eigene Bestätigung: set=%v err=%v", set, err)
	}
	if set, _ := env.eng.Shown(env.ctx, env.tenant, user, q.ID); set {
		t.Fatal("zweite Bestätigung darf shown_at nicht verschieben")
	}
	// reload: same question, now with time since display
	again, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil || again.ID != q.ID || again.ShownElapsedMs == nil {
		t.Fatalf("Neuladen: %+v err=%v", again, err)
	}
	ms := 1800
	rtt := 120
	choice := env.correctIndex(t, q.ID)
	res, err := env.eng.AnswerWith(env.ctx, env.tenant, user, q.ID, &choice, game.AnswerOpts{ClientElapsedMs: &ms, RTTMs: &rtt})
	if err != nil || !res.Correct {
		t.Fatalf("Antwort: %+v err=%v", res, err)
	}
	var clientMs, scoreMs int
	var ack bool
	if err := env.d.Sys.QueryRow(env.ctx, `SELECT client_elapsed_ms, score_ms, ack_missing FROM question_instances WHERE id=$1`, q.ID).
		Scan(&clientMs, &scoreMs, &ack); err != nil {
		t.Fatal(err)
	}
	// server measured only a few ms since display → client time is capped to the server time
	if clientMs != 1800 || ack || scoreMs > 1800 || scoreMs < 0 {
		t.Errorf("Zeitspalten: client %d score %d ack_missing %v", clientMs, scoreMs, ack)
	}
	if res.SpeedBonus != 0 {
		t.Errorf("Antwort < 300 ms nach Anzeige: kein Speed-Bonus erwartet, got %d", res.SpeedBonus)
	}
	if set, _ := env.eng.Shown(env.ctx, env.tenant, user, q.ID); set {
		t.Error("beantwortete Frage darf nicht mehr bestätigt werden")
	}

	// late confirmation: shown_at = issued_at + 5 s; answer without confirmation → ack_missing
	q2, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE question_instances SET issued_at = now() - interval '10 seconds' WHERE id=$1`, q2.ID)
	if set, _ := env.eng.Shown(env.ctx, env.tenant, user, q2.ID); !set {
		t.Fatal("Bestätigung q2")
	}
	if n := env.count(t, `SELECT count(*) FROM question_instances WHERE id=$1 AND shown_at = issued_at + interval '5 seconds'`, q2.ID); n != 1 {
		t.Error("shown_at nicht auf issued_at + 5 s begrenzt")
	}
	choice = env.correctIndex(t, q2.ID)
	res2, err := env.eng.AnswerWith(env.ctx, env.tenant, user, q2.ID, &choice, game.AnswerOpts{})
	if err != nil {
		t.Fatal(err)
	}
	// 5 s since display → time factor < 2, but > 1: bonus smaller than the base points
	if res2.SpeedBonus <= 0 || res2.SpeedBonus >= res2.BasePoints {
		t.Errorf("Speed-Bonus nach 5 s: base %d speed %d", res2.BasePoints, res2.SpeedBonus)
	}
	q3, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE question_instances SET issued_at = now() - interval '2 seconds' WHERE id=$1`, q3.ID)
	choice = env.correctIndex(t, q3.ID)
	res3, err := env.eng.Answer(env.ctx, env.tenant, user, q3.ID, &choice)
	if err != nil {
		t.Fatal(err)
	}
	if n := env.count(t, `SELECT count(*) FROM question_instances WHERE id=$1 AND ack_missing AND client_elapsed_ms IS NULL AND score_ms >= 2000`, q3.ID); n != 1 {
		t.Error("Antwort ohne Bestätigung: ack_missing/score_ms falsch")
	}
	if res3.SpeedBonus != res3.BasePoints {
		t.Errorf("2 s ab Ausgabe → ×2 erwartet: base %d speed %d", res3.BasePoints, res3.SpeedBonus)
	}
}

// Abandoned questions: Next and the lifecycle job count them like a timeout (wrong, combo lost, penalty from
// level 3), without double counting; older than 24 h are only marked as expired.
func TestAbandonedQuestionsCountAsTimeout(t *testing.T) {
	env := newTrainerEnv(t, 8)
	user := env.users[0]
	q1, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	// level 3 (≥ 383 XP), 1000 points, combo 3
	env.exec(t, `INSERT INTO player_stats (user_id, tenant_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, user, env.tenant.ID)
	env.exec(t, `UPDATE player_stats SET xp=400, level=3, points=1000, combo=3, answered=0 WHERE user_id=$1`, user)
	env.exec(t, `UPDATE question_instances SET issued_at = now() - interval '2 minutes' WHERE id=$1`, q1.ID)

	q2, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	if q2.ID == q1.ID {
		t.Fatal("abgelaufene Frage wurde erneut ausgegeben")
	}
	if n := env.count(t, `SELECT count(*) FROM question_instances WHERE id=$1 AND result='wrong' AND chosen_index=-1
		AND answered_at = issued_at + interval '60 seconds'`, q1.ID); n != 1 {
		t.Fatal("aufgegebene Frage nicht als Zeitablauf (falsch) gewertet")
	}
	st := env.stats(t, user)
	// 3 % of 1000, capped at what the question would have earned fast with combo 3
	penalty := min(30, game.FastPoints(env.count(t, `SELECT difficulty FROM question_instances WHERE id=$1`, q1.ID), 3, 0))
	if st.Combo != 0 || st.Answered != 1 || st.Points != int64(1000-penalty) {
		t.Errorf("nach Aufgabe: combo %d answered %d points %d (erwartet 0/1/%d)", st.Combo, st.Answered, st.Points, 1000-penalty)
	}
	if n := env.count(t, `SELECT count(*) FROM points_ledger WHERE user_id=$1 AND reason='wrong_penalty' AND points=$2`, user, -penalty); n != 1 {
		t.Error("Abzug fehlt im Punkte-Journal")
	}

	// identical to the timeout in the client (choice −1)
	minus := -1
	res, err := env.eng.Answer(env.ctx, env.tenant, user, q2.ID, &minus)
	if err != nil || !res.TimedOut || res.Correct {
		t.Fatalf("Client-Zeitablauf: %+v err=%v", res, err)
	}
	if n := env.count(t, `SELECT count(*) FROM question_instances WHERE id=$1 AND result='wrong' AND chosen_index=-1`, q2.ID); n != 1 {
		t.Error("Client-Zeitablauf: anderes Ergebnis als bei Aufgabe")
	}

	// lifecycle job: abandoned question (deadline + tolerance passed) → counted once
	q3, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE question_instances SET issued_at = now() - interval '2 minutes' WHERE id=$1`, q3.ID)
	before := env.stats(t, user).Answered
	rep, err := env.eng.RunLifecycle(env.ctx, env.tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.TimedOut != 1 || env.stats(t, user).Answered != before+1 {
		t.Errorf("Lebenszyklus: timedOut %d, answered %d → %d", rep.TimedOut, before, env.stats(t, user).Answered)
	}
	rep, err = env.eng.RunLifecycle(env.ctx, env.tenant.ID)
	if err != nil || rep.TimedOut != 0 || env.stats(t, user).Answered != before+1 {
		t.Errorf("zweiter Lauf zählt doppelt: %+v err=%v", rep, err)
	}
	// answer to the already counted question → already answered
	if _, err := env.eng.Answer(env.ctx, env.tenant, user, q3.ID, &minus); !errors.Is(err, game.ErrAlreadyAnswered) {
		t.Errorf("erwartet ErrAlreadyAnswered, got %v", err)
	}

	// older than 24 h: only expired, not counted
	q4, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE question_instances SET issued_at = now() - interval '25 hours' WHERE id=$1`, q4.ID)
	before = env.stats(t, user).Answered
	if rep, err = env.eng.RunLifecycle(env.ctx, env.tenant.ID); err != nil || rep.Expired != 1 || rep.TimedOut != 0 {
		t.Errorf("alte Frage: %+v err=%v", rep, err)
	}
	if env.stats(t, user).Answered != before {
		t.Error("alte Frage darf nicht als beantwortet zählen")
	}
}

// reload the result of an answered question (retry after network error).
func TestInstanceResult(t *testing.T) {
	env := newTrainerEnv(t, 8)
	user, other := env.users[0], env.users[1]
	q, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.eng.InstanceResult(env.ctx, env.tenant, user, q.ID); !errors.Is(err, game.ErrNotAnswered) {
		t.Fatalf("offene Frage: erwartet ErrNotAnswered, got %v", err)
	}
	choice := env.correctIndex(t, q.ID)
	res, err := env.eng.Answer(env.ctx, env.tenant, user, q.ID, &choice)
	if err != nil {
		t.Fatal(err)
	}
	got, err := env.eng.InstanceResult(env.ctx, env.tenant, user, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Correct || got.CorrectIndex != res.CorrectIndex || got.Points != res.Points || got.ChosenIndex == nil ||
		*got.ChosenIndex != choice || got.TotalPoints != res.TotalPoints || got.Combo != res.Combo || !got.Recovered {
		t.Errorf("Ergebnis weicht ab: %+v vs %+v", got, res)
	}
	if (res.Reveal == nil) != (got.Reveal == nil) {
		t.Errorf("Visitenkarte fehlt/zu viel: %v vs %v", got.Reveal, res.Reveal)
	}
	if _, err := env.eng.InstanceResult(env.ctx, env.tenant, other, q.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("fremde Frage: erwartet ErrNotFound, got %v", err)
	}
}

// Image handles: only for the own question, open or until 10 min after the answer; payload contains no keys.
func TestInstanceMediaAccess(t *testing.T) {
	env := newTrainerEnv(t, 8)
	user, other := env.users[0], env.users[1]
	var id uuid.UUID
	if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
		var err error
		id, err = store.InsertInstance(env.ctx, tx, store.NewInstance{TenantID: env.tenant.ID, UserID: user, Kind: "personalized",
			Payload: store.StoredPayload{InstancePayload: store.InstancePayload{Kind: "personalized", TextDe: "Wer?", Image: "t/p1.jpg",
				Options: []store.PayloadOption{{De: "A", Image: "t/p2.jpg"}, {De: "B"}, {De: "C"}, {De: "D"}}}},
			CorrectIndex: 0, Difficulty: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	key := func(u uuid.UUID, n int) (string, error) { return env.eng.InstanceMedia(env.ctx, env.tenant, u, id, n) }
	if k, err := key(user, 0); err != nil || k != "t/p1.jpg" {
		t.Fatalf("Fragebild: %q %v", k, err)
	}
	if k, err := key(user, 1); err != nil || k != "t/p2.jpg" {
		t.Fatalf("Antwortbild: %q %v", k, err)
	}
	for _, n := range []int{2, 5, -1} { // without image / outside
		if _, err := key(user, n); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("n=%d: erwartet ErrNotFound, got %v", n, err)
		}
	}
	if _, err := key(other, 0); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("fremde Person: erwartet ErrNotFound, got %v", err)
	}
	// open, but deadline expired
	env.exec(t, `UPDATE question_instances SET issued_at = now() - interval '2 minutes' WHERE id=$1`, id)
	if _, err := key(user, 0); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("abgelaufen: erwartet ErrNotFound, got %v", err)
	}
	// answered 5 min ago → still visible (result view), 11 min ago → no longer
	env.exec(t, `UPDATE question_instances SET result='wrong', answered_at = now() - interval '5 minutes' WHERE id=$1`, id)
	if _, err := key(user, 0); err != nil {
		t.Errorf("kurz nach der Antwort: %v", err)
	}
	env.exec(t, `UPDATE question_instances SET answered_at = now() - interval '11 minutes' WHERE id=$1`, id)
	if _, err := key(user, 0); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("lange nach der Antwort: erwartet ErrNotFound, got %v", err)
	}

	// served questions contain only handles
	q, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range q.Options {
		if o.Image != "" && o.Image != game.MediaHandle(q.ID, i+1) {
			t.Errorf("Antwort %d: Schlüssel statt Handle: %q", i, o.Image)
		}
	}
	if q.Image != "" && q.Image != game.MediaHandle(q.ID, 0) {
		t.Errorf("Fragebild: Schlüssel statt Handle: %q", q.Image)
	}
}

// Question of the day: content identical for all, answer order shuffled per person.
func TestQotDShuffledPerUser(t *testing.T) {
	env := newTrainerEnv(t, 16)
	positions := map[int]bool{}
	var sets []map[string]bool
	started, replaced := 0, 0
	for _, u := range env.users {
		st, err := env.eng.QotD(env.ctx, env.tenant, u, true)
		if err != nil {
			t.Fatal(err)
		}
		if st.Question == nil {
			t.Fatalf("no QotD ticket: %+v", st)
		}
		if st.Personal {
			replaced++
			continue // target person: own replacement question
		}
		started++
		correct := env.correctIndex(t, st.Question.ID)
		positions[correct] = true
		var correctText string
		var payload store.StoredPayload
		var raw []byte
		if err := env.d.Sys.QueryRow(env.ctx, `SELECT payload FROM question_instances WHERE id=$1`, st.Question.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		set := map[string]bool{}
		for i, o := range payload.Options {
			set[o.De+"|"+o.Image] = true
			if i == correct {
				correctText = o.De + "|" + o.Image
			}
		}
		sets = append(sets, set)
		// correct answer is the same for all (frozen)
		var frozen store.QotD
		if err := env.d.InTenant(env.ctx, env.tenant.ID, func(tx pgx.Tx) error {
			var err error
			day := qotdDay(env.tenant, time.Now())
			frozen, err = store.GetQotD(env.ctx, tx, day)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		var fp store.StoredPayload
		_ = json.Unmarshal(frozen.Payload, &fp)
		if want := fp.Options[*frozen.CorrectIndex]; correctText != want.De+"|"+want.Image {
			t.Fatalf("richtige Antwort verändert: %q vs %q", correctText, want.De)
		}
	}
	if started < 10 {
		t.Fatalf("zu wenige QotD-Tickets: %d", started)
	}
	if replaced > 1 {
		t.Errorf("too many replacement questions of the day: %d", replaced)
	}
	if len(positions) < 2 {
		t.Errorf("Reihenfolge nicht je Person gemischt: Positionen %v", positions)
	}
	for _, s := range sets[1:] {
		if len(s) != len(sets[0]) {
			t.Fatal("Antworten unterscheiden sich zwischen Personen")
		}
		for k := range s {
			if !sets[0][k] {
				t.Fatalf("Antwort %q fehlt bei anderer Person", k)
			}
		}
	}
}

// qotdDay: the tenant's current calendar day as UTC midnight (key of question_of_day).
func qotdDay(tn store.Tenant, now time.Time) time.Time {
	l := now.In(tn.Location())
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}
