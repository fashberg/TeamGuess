package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/graph"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

const (
	KindModerate  = "moderate_question"
	KindLifecycle = "lifecycle"
	KindQotD      = "qotd"
	KindGraphSync = "graph_sync"
	KindModSweep  = "moderation_sweep"
	// KindAIRetry: hourly, questions whose AI check gave up (ai_error) get another moderation run
	KindAIRetry     = "ai_retry"
	KindJobsCleanup = "jobs_cleanup"
	KindSpecials    = "special_templates"
	KindUploads     = "uploads_cleanup"
	// KindPrivacyCleanup: daily per tenant, delete game data of disabled accounts (last activity > 4 weeks)
	// and remaining data of opt-out accounts (game.CleanupInactive), delete inactive demo guests (game.CleanupGuests),
	// purge people soft-deleted more than 30 days ago (game.PurgeDeleted)
	KindPrivacyCleanup = "privacy_cleanup"
	// KindBotDetect: nightly per tenant (from BotDetectHour local time) bot detection over the last 7 days (game.DetectBots)
	KindBotDetect = "bot_detect"
	// KindPhotoTraits: every 5 minutes per open tenant, one batch of the Gesichts-Match photo analysis
	// (game.RunPhotoTraits; deletes all traits when the effective setting is off)
	KindPhotoTraits = "photo_traits"
	// KindLogsCleanup: daily retention of system_logs (LOG_RETENTION_DAYS / AUDIT_RETENTION_DAYS, logs.Cleanup)
	KindLogsCleanup = "logs_cleanup"
	// KindRecropAuto: one-off recalculation of a tenant's auto-cropped photos after the auto crop geometry changed
	// (game.RecropAuto, batches; enqueued by a migration with RecropPayload.Before = the migration time)
	KindRecropAuto = "recrop_auto"
	// KindKidsSync: daily per family tenant right after midnight (tenant's local time) – kids mode: players who
	// turned 14 get their kids score merged into the normal score, stale score modes are aligned (game.RunKidsSync)
	KindKidsSync = "kids_sync"
	// KindChatMail: hourly per open tenant during the day (ChatMailSlot, tenant's local time) – the daily email about
	// unread chat messages (api.Server.RunChatMailDigest; registered via RegisterChatMail because it needs the mailer)
	KindChatMail = "chat_mail"
	// KindDemoGuests: every 5 minutes per demo tenant – purge guests whose session ended (game.CleanupExpiredGuests)
	// incl. their uploads, and unreferenced question images older than the guest session
	KindDemoGuests = "demo_guests"
	// KindDemoReset: nightly per demo tenant (DemoResetHours, tenant's local time) – everything back to the seeded
	// state (api.Server.ResetDemoTenant; registered via RegisterDemoReset because it needs sessions and caches)
	KindDemoReset = "demo_reset"
)

// RegisterDemoReset wires the nightly demo tenant reset (run = api.Server.ResetDemoTenant). Must be called before
// Queue.Run.
func RegisterDemoReset(q *Queue, run func(ctx context.Context, tenantID uuid.UUID) error) {
	q.Register(KindDemoReset, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		return run(ctx, p.TenantID)
	}})
}

// DemoResetHours: the nightly demo reset runs once per day inside this window (tenant's local time, [from, to)) –
// an API started later in the day doesn't reset in the middle of visitors' sessions; a missed night is skipped.
var DemoResetHours = [2]int{4, 6}

// DemoResetSlot returns the dedupe key (date) of the demo reset inside DemoResetHours.
func DemoResetSlot(local time.Time) (string, bool) {
	if local.Hour() < DemoResetHours[0] || local.Hour() >= DemoResetHours[1] {
		return "", false
	}
	return local.Format("20060102"), true
}

// RegisterChatMail wires the daily chat email (run = api.Server.RunChatMailDigest). Must be called before Queue.Run.
func RegisterChatMail(q *Queue, run func(ctx context.Context, tenantID uuid.UUID) error) {
	q.Register(KindChatMail, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		return run(ctx, p.TenantID)
	}})
}

// ChatMailHours: the chat email goes out between these hours (tenant's local time, [from, to)) – no mails at night.
var ChatMailHours = [2]int{8, 21}

// ChatMailSlot returns the dedupe key of the current hourly chat email run (e.g. "2026103114") inside ChatMailHours.
func ChatMailSlot(local time.Time) (string, bool) {
	if local.Hour() < ChatMailHours[0] || local.Hour() >= ChatMailHours[1] {
		return "", false
	}
	return local.Format("2006010215"), true
}

// RecropPayload: tenant + cut-off (crops checked after it are done).
type RecropPayload struct {
	TenantID uuid.UUID `json:"tenantId"`
	Before   time.Time `json:"before"`
	Batch    int       `json:"batch,omitempty"`
}

// RegisterLogsCleanup wires the daily system_logs retention (days <= 0 keep the respective rows forever).
func RegisterLogsCleanup(q *Queue, sys logs.DB, logDays, auditDays int) {
	q.Register(KindLogsCleanup, Handler{Run: func(ctx context.Context, _ json.RawMessage) error {
		n, c, err := logs.Cleanup(ctx, sys, time.Now(), logDays, auditDays)
		if n > 0 || c > 0 {
			slog.Info("system logs cleanup", "deleted", n, "deletedCritical", c, "logDays", logDays, "auditDays", auditDays)
		}
		return err
	}})
}

type TenantPayload struct {
	TenantID    uuid.UUID `json:"tenantId"`
	QuestionID  uuid.UUID `json:"questionId,omitempty"`
	BypassQuota bool      `json:"bypassQuota,omitempty"` // admin retry: doesn't count against the creator's AI quota
}

// quotaDelay: offset after midnight for deferred moderations (plus jitter against load spikes).
const quotaDelay = 5 * time.Minute

// DeferModeration schedules a moderation deferred due to AI quota for the next day.
func DeferModeration(ctx context.Context, q *Queue, p TenantPayload, resetAt time.Time) error {
	runAt := resetAt.Add(quotaDelay + rand.N(10*time.Minute))
	return q.Enqueue(ctx, KindModerate, TenantPayload{TenantID: p.TenantID, QuestionID: p.QuestionID},
		"mod:"+p.QuestionID.String()+":quota:"+resetAt.Format("20060102"), runAt)
}

// RegisterAll wires the job kinds to the engine and syncer.
func RegisterAll(q *Queue, eng *game.Engine, syncer *graph.Syncer) {
	q.Register(KindModerate, Handler{
		Run: func(ctx context.Context, raw json.RawMessage) error {
			var p TenantPayload
			if err := json.Unmarshal(raw, &p); err != nil {
				return err
			}
			err := eng.ProcessQuestion(ctx, p.TenantID, p.QuestionID, p.BypassQuota)
			var qe game.AIQuotaError
			if errors.As(err, &qe) { // quota exhausted → retry tomorrow (no retry/backoff)
				return DeferModeration(ctx, q, p, qe.ResetAt)
			}
			return err
		},
		GiveUp: func(ctx context.Context, raw json.RawMessage, err error) {
			var p TenantPayload
			if json.Unmarshal(raw, &p) == nil {
				_ = eng.MarkForReview(ctx, p.TenantID, p.QuestionID, "ai_error")
			}
		},
	})
	q.Register(KindLifecycle, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		if n, err := eng.RefreshGenders(ctx, p.TenantID); err != nil { // catch-all for inferred genders
			slog.Warn("gender refresh", "tenant", p.TenantID, "err", err)
		} else if n > 0 {
			eng.InvalidateDirectoryOnly(p.TenantID)
		}
		rep, err := eng.RunLifecycle(ctx, p.TenantID)
		if err == nil && (rep.Deactivated > 0 || rep.AutoOff > 0) {
			slog.Info("lifecycle", "tenant", p.TenantID, "deactivated", rep.Deactivated, "autogen_off", rep.AutoOff)
		}
		return err
	}})
	q.Register(KindQotD, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		tenant, err := store.GetTenant(ctx, eng.DB.Sys, p.TenantID)
		if err != nil {
			return err
		}
		now := time.Now().In(tenant.Location())
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return eng.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			_, err := eng.EnsureQotD(ctx, tx, tenant, day)
			if err == game.ErrQotDUnavailable {
				return nil
			}
			return err
		})
	}})
	q.Register(KindGraphSync, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		_, err := syncer.Sync(ctx, p.TenantID)
		if errors.Is(err, graph.ErrConfig) {
			return nil // status is stored on the tenant; no retry
		}
		if err == nil { // after the import: recompute questions
			AfterDirectoryChange(ctx, q, eng, p.TenantID)
		}
		return err
	}})
	q.Register(KindSpecials, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		res, err := eng.RefreshSpecials(ctx, p.TenantID, false)
		if err == nil && res != "unchanged" {
			slog.Info("special templates", "tenant", p.TenantID, "result", res)
		}
		return err
	}})
	q.Register(KindModSweep, Handler{Run: func(ctx context.Context, _ json.RawMessage) error {
		refs, err := store.PendingQuestions(ctx, eng.DB.Sys, time.Now().Add(-2*time.Minute))
		if err != nil {
			return err
		}
		for _, r := range refs {
			_ = q.Enqueue(ctx, KindModerate, TenantPayload{TenantID: r.TenantID, QuestionID: r.ID}, "mod:"+r.ID.String(), time.Time{})
		}
		return nil
	}})
	q.Register(KindAIRetry, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		refs, err := store.RequeueAIErrors(ctx, eng.DB.Sys)
		if err != nil {
			return err
		}
		stamp := time.Now().Format("2006010215")
		for _, r := range refs {
			_ = q.Enqueue(ctx, KindModerate, TenantPayload{TenantID: r.TenantID, QuestionID: r.ID}, "mod:"+r.ID.String()+":auto:"+stamp, time.Time{})
		}
		if len(refs) > 0 {
			slog.Info("ai retry", "questions", len(refs))
		}
		return nil
	}})
	q.Register(KindUploads, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		rep, err := CleanupUploads(ctx, eng.DB.Sys, eng.Storage, p.TenantID, time.Now())
		if err == nil && (rep.Deleted > 0 || rep.Failed > 0) {
			slog.Info("uploads cleanup", "tenant", p.TenantID, "files", rep.Files, "deleted", rep.Deleted, "failed", rep.Failed)
		}
		if err != nil {
			return err
		}
		rep, err = CleanupChatMedia(ctx, eng.DB.Sys, eng.Storage, p.TenantID, time.Now())
		if err == nil && (rep.Deleted > 0 || rep.Failed > 0) {
			slog.Info("chat media cleanup", "tenant", p.TenantID, "files", rep.Files, "deleted", rep.Deleted, "failed", rep.Failed)
		}
		return err
	}})
	q.Register(KindPrivacyCleanup, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		users, rows, err := eng.CleanupInactive(ctx, p.TenantID, time.Now())
		if err != nil {
			return err
		}
		if users > 0 {
			slog.Info("audit: inactive game data purged", "tenant", p.TenantID, "users", users, "rows", rows, "auto", true,
				"critical", true) // privacy deletion
		}
		if n, err := eng.CleanupGuests(ctx, p.TenantID, time.Now()); err != nil {
			return err
		} else if n > 0 {
			slog.Info("guest cleanup", "tenant", p.TenantID, "guests", n)
		}
		// soft-deleted people: final purge after store.DeletedRetention (logged inside)
		if _, _, err := eng.PurgeDeleted(ctx, p.TenantID, time.Now()); err != nil {
			return err
		}
		// soft-deleted company/family questions: final purge after store.DeletedRetention
		if n, err := eng.PurgeDeletedCompanyQuestions(ctx, p.TenantID, time.Now()); err != nil {
			return err
		} else if n > 0 {
			slog.Info("audit: deleted questions purged", "tenant", p.TenantID, "questions", n, "auto", true, "critical", true)
		}
		inst, ledger, err := eng.CleanupAnswers(ctx, p.TenantID, time.Now())
		if err == nil && (inst > 0 || ledger > 0) {
			slog.Info("answer retention", "tenant", p.TenantID, "instances", inst, "ledgerRows", ledger)
		}
		return err
	}})
	q.Register(KindBotDetect, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		rep, err := eng.DetectBots(ctx, p.TenantID, time.Now())
		if err == nil && (rep.Flags > 0 || rep.Hidden > 0) {
			slog.Info("bot detection", "tenant", p.TenantID, "players", rep.Players, "flags", rep.Flags, "hidden", rep.Hidden)
		}
		return err
	}})
	q.Register(KindPhotoTraits, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		rep, err := eng.RunPhotoTraits(ctx, p.TenantID)
		if err == nil && (rep.Analyzed > 0 || rep.Failed > 0 || rep.Stale > 0 || rep.Colors > 0 || rep.Cropped+rep.NoFace+rep.CropFailed > 0) {
			slog.Info("photo traits", "tenant", p.TenantID, "analyzed", rep.Analyzed, "cached", rep.Cached, "touched", rep.Touched,
				"stale", rep.Stale, "failed", rep.Failed, "disabled", rep.Disabled, "colors", rep.Colors, "colorsFailed", rep.ColorsFailed,
				"cropped", rep.Cropped, "noFace", rep.NoFace, "cropFailed", rep.CropFailed)
		}
		return err
	}})
	q.Register(KindRecropAuto, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p RecropPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		n, more, err := eng.RecropAuto(ctx, p.TenantID, p.Before)
		slog.Info("recrop auto", "tenant", p.TenantID, "recropped", n, "more", more, "batch", p.Batch)
		if err == nil && more {
			next := RecropPayload{TenantID: p.TenantID, Before: p.Before, Batch: p.Batch + 1}
			err = q.Enqueue(ctx, KindRecropAuto, next, fmt.Sprintf("recropauto:%s:%d:%d", p.TenantID, p.Before.Unix(), next.Batch), time.Time{})
		}
		return err
	}})
	q.Register(KindKidsSync, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		tenant, err := store.GetTenant(ctx, eng.DB.Sys, p.TenantID)
		if err != nil {
			return err
		}
		n, err := eng.RunKidsSync(ctx, tenant)
		if n > 0 {
			slog.Info("kids sync", "tenant", p.TenantID, "changed", n)
		}
		return err
	}})
	q.Register(KindDemoGuests, Handler{Run: func(ctx context.Context, raw json.RawMessage) error {
		var p TenantPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		tenant, err := store.GetTenant(ctx, eng.DB.Sys, p.TenantID)
		if err != nil || !tenant.Settings.Demo {
			return err
		}
		return RunDemoGuestCleanup(ctx, eng, tenant, time.Now())
	}})
	q.Register(KindJobsCleanup, Handler{Run: func(ctx context.Context, _ json.RawMessage) error {
		q.Cleanup(ctx)
		return nil
	}})
}

// RunDemoGuestCleanup: purge the expired guests of a demo tenant with their uploads, then the question images
// nobody saved within a guest session.
func RunDemoGuestCleanup(ctx context.Context, eng *game.Engine, t store.Tenant, now time.Time) error {
	rep, err := eng.CleanupExpiredGuests(ctx, t, now)
	if rep.Guests > 0 {
		slog.Info("audit: demo guests purged", "tenant", t.ID, "guests", rep.Guests, "questions", rep.Questions,
			"files", rep.Files, "auto", true)
	}
	if err != nil {
		return err
	}
	up, err := CleanupUploadsOlderThan(ctx, eng.DB.Sys, eng.Storage, t.ID, now, auth.DemoSessionAge+game.DemoGuestGrace)
	if up.Deleted > 0 || up.Failed > 0 {
		slog.Info("demo uploads cleanup", "tenant", t.ID, "deleted", up.Deleted, "failed", up.Failed)
	}
	return err
}

// AfterDirectoryChange: after an import (Graph sync or XLSX), clear the directory cache, repair the
// question of the day and reschedule lifecycle + special questions.
func AfterDirectoryChange(ctx context.Context, q *Queue, eng *game.Engine, tenantID uuid.UUID) {
	p := TenantPayload{TenantID: tenantID}
	stamp := time.Now().Format("200601021504")
	eng.InvalidateDirectory(tenantID)                            // autogen questions use the new directory immediately
	if _, err := eng.RefreshGenders(ctx, tenantID); err != nil { // names may have changed
		slog.Warn("gender refresh", "tenant", tenantID, "err", err)
	}
	EnqueuePhotoTraits(ctx, q, tenantID) // new/changed photos: analyze now instead of at the next slot
	// Question of the day: if an involved person is missing (disabled, opt-out), fix or replace it
	if err := eng.RepairQotD(ctx, tenantID); err != nil {
		slog.Warn("qotd repair", "tenant", tenantID, "err", err)
	}
	_ = q.Enqueue(ctx, KindLifecycle, p, "lifecycle:"+tenantID.String()+":sync:"+stamp, time.Time{})
	// Special questions: results are computed live anyway; AI suggestions only on changed data
	_ = q.Enqueue(ctx, KindSpecials, p, "specials:"+tenantID.String()+":"+stamp, time.Time{})
}

// RunScheduler creates periodic jobs (idempotent via dedupe_key).
func RunScheduler(ctx context.Context, q *Queue, sys store.Q) {
	tick := func() {
		now := time.Now()
		tenants, err := store.ListTenants(ctx, sys)
		if err != nil {
			slog.Warn("scheduler", "err", err)
			return
		}
		_ = q.Enqueue(ctx, KindModSweep, nil, "sweep:"+now.Format("200601021504"), time.Time{})
		_ = q.Enqueue(ctx, KindAIRetry, nil, "airetry:"+now.Format("2006010215"), time.Time{})
		_ = q.Enqueue(ctx, KindJobsCleanup, nil, "cleanup:"+now.Format("20060102"), time.Time{})
		if _, ok := q.handlers[KindLogsCleanup]; ok {
			_ = q.Enqueue(ctx, KindLogsCleanup, nil, "logscleanup:"+now.Format("20060102"), time.Time{})
		}
		for _, t := range tenants {
			if t.Settings.Demo { // public demo tenants: short-lived guests, nightly reset (also when suspended)
				p := TenantPayload{TenantID: t.ID}
				_ = q.Enqueue(ctx, KindDemoGuests, p, "demoguests:"+t.ID.String()+":"+PhotoTraitsSlot(now), time.Time{})
				if _, ok := q.handlers[KindDemoReset]; ok {
					if slot, ok := DemoResetSlot(now.In(t.Location())); ok {
						_ = q.Enqueue(ctx, KindDemoReset, p, "demoreset:"+t.ID.String()+":"+slot, time.Time{})
					}
				}
			}
			// Clean up orphaned question images daily (also for suspended tenants)
			_ = q.Enqueue(ctx, KindUploads, TenantPayload{TenantID: t.ID}, "uploads:"+t.ID.String()+":"+now.Format("20060102"), time.Time{})
			// Privacy: delete game data of inactive/disabled accounts (also for suspended tenants)
			_ = q.Enqueue(ctx, KindPrivacyCleanup, TenantPayload{TenantID: t.ID}, "privacy:"+t.ID.String()+":"+now.Format("20060102"), time.Time{})
			if !t.Open() { // active or invite mode; suspended tenants are dormant
				continue
			}
			local := now.In(t.Location())
			// Bot detection once per night (from 3:30 local time, after startup on that day)
			if slot, ok := BotDetectSlot(local); ok {
				_ = q.Enqueue(ctx, KindBotDetect, TenantPayload{TenantID: t.ID}, "botdetect:"+t.ID.String()+":"+slot, time.Time{})
			}
			p := TenantPayload{TenantID: t.ID}
			// Gesichts-Match: one batch every 5 minutes (works off existing photos, picks up new ones/re-crops)
			_ = q.Enqueue(ctx, KindPhotoTraits, p, "phototraits:"+t.ID.String()+":"+PhotoTraitsSlot(now), time.Time{})
			_ = q.Enqueue(ctx, KindLifecycle, p, "lifecycle:"+t.ID.String()+":"+now.Format("2006010215"), time.Time{})
			_ = q.Enqueue(ctx, KindQotD, p, "qotd:"+t.ID.String()+":"+local.Format("20060102"), time.Time{})
			if _, ok := q.handlers[KindChatMail]; ok && !t.Settings.Demo {
				if slot, ok := ChatMailSlot(local); ok {
					_ = q.Enqueue(ctx, KindChatMail, p, "chatmail:"+t.ID.String()+":"+slot, time.Time{})
				}
			}
			if t.IsFamily() { // kids mode: 14th birthdays of the new day (first tick after local midnight)
				_ = q.Enqueue(ctx, KindKidsSync, p, "kids:"+t.ID.String()+":"+local.Format("20060102"), time.Time{})
			}
			year, week := local.ISOWeek()
			_ = q.Enqueue(ctx, KindSpecials, p, fmt.Sprintf("specials:%s:w%d-%02d", t.ID, year, week), time.Time{})
			if t.EntraTenantID != nil && !t.Settings.IsManual() && plans.SSOAllowed(t) {
				_ = q.Enqueue(ctx, KindGraphSync, p, "sync:"+t.ID.String()+":"+SyncSlot(local), time.Time{})
			}
		}
	}
	tick()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
		}
	}
}

// PhotoTraitsSlot: dedupe key of the 5-minute photo traits slot (e.g. "202610241505").
func PhotoTraitsSlot(now time.Time) string {
	return now.UTC().Truncate(5 * time.Minute).Format("200601021504")
}

// EnqueuePhotoTraits schedules an extra photo traits run for a tenant now (after imports, setting changes).
func EnqueuePhotoTraits(ctx context.Context, q *Queue, tenantID uuid.UUID) {
	_ = q.Enqueue(ctx, KindPhotoTraits, TenantPayload{TenantID: tenantID},
		"phototraits:"+tenantID.String()+":now:"+time.Now().Format("20060102150405"), time.Time{})
}

// SyncSlots: automatic import every day at 7:30 and 19:30 (tenant's local time).
var SyncSlots = [][2]int{{7, 30}, {19, 30}}

// SyncSlot returns the most recently reached time slot as dedupe key (e.g. "20261024-0730").
// Before 7:30 the previous day's evening slot still applies → nothing is imported twice after a restart.
func SyncSlot(local time.Time) string {
	for i := len(SyncSlots) - 1; i >= 0; i-- {
		h, m := SyncSlots[i][0], SyncSlots[i][1]
		at := time.Date(local.Year(), local.Month(), local.Day(), h, m, 0, 0, local.Location())
		if !local.Before(at) {
			return at.Format("20060102-1504")
		}
	}
	last := SyncSlots[len(SyncSlots)-1]
	y := local.AddDate(0, 0, -1)
	return time.Date(y.Year(), y.Month(), y.Day(), last[0], last[1], 0, 0, local.Location()).Format("20060102-1504")
}

// BotDetectAt: time of day (tenant's local time) from which the nightly bot detection runs.
var BotDetectAt = [2]int{3, 30}

// BotDetectSlot returns the dedupe key (date) of the bot detection once BotDetectAt is reached.
// A restart later that day doesn't create a second run (same key).
func BotDetectSlot(local time.Time) (string, bool) {
	at := time.Date(local.Year(), local.Month(), local.Day(), BotDetectAt[0], BotDetectAt[1], 0, 0, local.Location())
	if local.Before(at) {
		return "", false
	}
	return local.Format("20060102"), true
}
