package game

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/store"
)

// EnsureSpecials creates the built-in special templates once (can be turned off, not deleted).
func EnsureSpecials(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) error {
	// lock until end of transaction: otherwise parallel calls (e.g. two admin tabs + job) create duplicates
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('special_templates:' || $1::text, 0))`, tenantID); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM special_templates WHERE source='builtin'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	for _, t := range BuiltinSpecials(tenantID) {
		if _, err := store.InsertSpecial(ctx, tx, t); err != nil {
			return err
		}
	}
	return nil
}

// RefreshSpecials: ensure built-in templates and generate AI suggestions (15 types) –
// only if the directory has changed since the last run (or force).
// Result: "generated" | "unchanged" | "ai_disabled" | "empty".
func (e *Engine) RefreshSpecials(ctx context.Context, tenantID uuid.UUID, force bool) (string, error) {
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return "", err
	}
	if tenant.IsFamily() { // family tenants: no special templates (counts are ordinary family templates)
		return "empty", nil
	}
	var dir *Directory
	var existing []string
	invalid := 0
	if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		if err := EnsureSpecials(ctx, tx, tenantID); err != nil {
			return err
		}
		entries, err := store.LoadDirectory(ctx, tx)
		if err != nil {
			return err
		}
		dir = NewDirectory(entries)
		list, err := store.ListSpecials(ctx, tx, false)
		for _, t := range list {
			// delete older AI templates with nonsensical operators ("locations ending in Zürich") → regenerate
			if t.Source == "ai" && t.Kind == "count" && ai.SpecialOpAllowed(t.Field, t.Op, t.ValueMode, t.Value) != nil {
				if err := store.DeleteSpecial(ctx, tx, t.ID); err != nil {
					return err
				}
				invalid++
				continue
			}
			// active AI templates are replaced; turned-off ones stay and should not be suggested again
			if t.Source != "ai" || !t.Enabled {
				existing = append(existing, t.TextEn)
			}
		}
		return err
	}); err != nil {
		return "", err
	}
	if len(dir.Users) < 5 {
		return "empty", nil
	}
	hash := DirectoryHash(dir)
	old, _, err := store.GetSpecialHash(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return "", err
	}
	if !force && old == hash && invalid == 0 {
		return "unchanged", nil
	}
	s := e.AISettings(ctx, tenant)
	if !s.Enabled {
		return "ai_disabled", nil
	}
	provider, err := e.Provider(s)
	if err != nil {
		return "", err
	}
	refund, err := e.ChargeDemoAI(ctx, tenant, s) // demo tenants: from the demo pool
	if err != nil {
		return "ai_quota", nil
	}
	sugg, err := ai.SuggestSpecials(ctx, provider, tenant.Name, FacetSummary(dir), existing, s.Hints)
	if err != nil {
		refund()
		return "", err
	}
	// only accept suggestions that actually yield a question with the current data
	var keep []store.SpecialTemplate
	for _, sg := range sugg {
		t := store.SpecialTemplate{TenantID: tenantID, Kind: sg.Kind, Field: sg.Field, Op: sg.Op, ValueMode: sg.ValueMode,
			Value: sg.Value, MinCount: sg.MinCount, MinLevel: sg.MinLevel, TextDe: sg.TextDe, TextEn: sg.TextEn,
			Source: "ai", Enabled: true}
		if _, ok := GenerateSpecial(dir, t, tenant.Name, newRng()); ok {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		return "", errors.New("keiner der KI-Vorschläge passt zu den Verzeichnisdaten")
	}
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		// turned-off AI templates are kept (admin decision), active ones are replaced
		if _, err := tx.Exec(ctx, `DELETE FROM special_templates WHERE source='ai' AND enabled`); err != nil {
			return err
		}
		for _, t := range keep {
			if _, err := store.InsertSpecial(ctx, tx, t); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		err = store.SetSpecialHash(ctx, e.DB.Sys, tenantID, hash)
	}
	if err != nil {
		return "", fmt.Errorf("specials speichern: %w", err)
	}
	slog.Info("special templates generated", "tenant", tenant.Slug, "count", len(keep))
	return "generated", nil
}
