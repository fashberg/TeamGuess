package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Family XLSX import (§5.4): persons sheet only, no relations, no points (source=xlsx, created_by = admin).

func (s *Server) familyImportTemplate(w http.ResponseWriter, lang string) {
	raw, err := directory.FamilyTemplate(lang)
	if err != nil {
		writeErr(w, 500, "internal")
		return
	}
	name := "teamguess-familie-vorlage.xlsx"
	if lang == "en" {
		name = "teamguess-family-template.xlsx"
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

// importFamilyXLSX: preview (dryRun) / apply of a family persons file.
func (s *Server) importFamilyXLSX(w http.ResponseWriter, r *http.Request, t store.Tenant, file multipart.File, dryRun bool) {
	rows, err := directory.ParseFamilyXLSX(file)
	switch {
	case errors.Is(err, directory.ErrNotXLSX):
		writeErr(w, 400, "invalid_xlsx")
		return
	case errors.Is(err, directory.ErrNoHeader):
		writeErr(w, 400, "header_missing")
		return
	case errors.Is(err, directory.ErrTooManyRows):
		writeErr(w, 400, "too_many_rows")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	results, sum, err := s.applyFamilyImport(r.Context(), t, principal(r).UserID, rows, dryRun)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !dryRun {
		status := fmt.Sprintf("ok (xlsx): %d neu, %d aktualisiert, %d unverändert, %d Fehler", sum.Created, sum.Updated, sum.Unchanged, sum.Errors)
		if sum.SkippedPlan > 0 {
			status += fmt.Sprintf(", %d wegen Tarif-Limit übersprungen", sum.SkippedPlan)
		}
		_ = store.SetSyncStatus(r.Context(), s.DB.Sys, t.ID, status)
		s.invalidateTenant(t.ID)
		s.Engine.InvalidateDirectory(t.ID)
		slog.InfoContext(r.Context(), "family xlsx import", "tenant", t.Slug, "by", principal(r).UserID, "status", status)
	}
	writeJSON(w, 200, map[string]any{"dryRun": dryRun, "deactivateMissing": false, "summary": sum, "rows": results})
}

func (s *Server) applyFamilyImport(ctx context.Context, t store.Tenant, by uuid.UUID, rows []directory.FamilyImportRow, dryRun bool) ([]importRowResult, importSummary, error) {
	results := make([]importRowResult, len(rows))
	var sum importSummary
	ctx = store.WithAuditSource(ctx, store.AuditSrcImport)
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		budget, err := plans.NewObjectBudget(ctx, tx, t)
		if err != nil {
			return err
		}
		persons, err := store.ListFamilyPersons(ctx, tx)
		if err != nil {
			return err
		}
		byUser := map[uuid.UUID]store.FamilyPerson{}
		byKey := map[string]store.FamilyPerson{}
		for _, p := range persons {
			if p.UserID != nil {
				byUser[*p.UserID] = p
			}
			byKey[personFP(p)] = p
		}
		var creator *uuid.UUID
		if _, err := store.GetUser(ctx, tx, by); err == nil {
			creator = &by
		}
		for i, row := range rows {
			res := importRowResult{Row: row.Row, Email: row.Email, DisplayName: row.DisplayName(), Errors: row.Errors, Warnings: row.Warnings}
			sum.Rows++
			if !row.OK() {
				res.Status = "error"
				sum.Errors++
				results[i] = res
				continue
			}
			sum.Valid++
			in := store.FamilyPerson{Kind: row.Kind, GivenName: row.GivenName, MiddleName: row.MiddleName, Surname: row.Surname,
				MaidenName: row.MaidenName, Gender: row.Gender, Residence: row.Residence, Birth: row.BirthDate,
				Death: row.DeathDate, Deceased: row.Deceased, Profession: row.Profession, Species: row.Species, Source: store.FamilySourceXLSX,
				CreatedBy: creator}
			// match: email → linked person, else name + birth date
			var userID *uuid.UUID
			var existing *store.FamilyPerson
			if row.Email != "" {
				if u, err := store.GetUserByEmail(ctx, tx, t.ID, row.Email); err == nil {
					userID = &u.ID
					if p, ok := byUser[u.ID]; ok {
						existing = &p
					}
				} else if !errors.Is(err, store.ErrNotFound) {
					return err
				}
			}
			if existing == nil {
				if p, ok := byKey[personFP(in)]; ok {
					existing = &p
					if userID != nil && p.UserID != nil && *p.UserID != *userID {
						res.Status, res.Errors = "error", append(res.Errors, "email_conflict")
						sum.Errors++
						results[i] = res
						continue
					}
				}
			}
			if existing != nil {
				upd := *existing
				changed := mergeImported(&upd, in)
				if changed {
					if _, err := store.UpdateFamilyPerson(ctx, tx, upd); err != nil {
						if errors.Is(err, store.ErrDuplicatePerson) {
							res.Status, res.Errors = "error", append(res.Errors, "duplicate_person")
							sum.Errors++
							results[i] = res
							continue
						}
						return err
					}
					res.Status = "updated"
					sum.Updated++
				} else {
					res.Status = "unchanged"
					sum.Unchanged++
				}
				if userID != nil && existing.UserID == nil {
					if err := store.LinkFamilyPerson(ctx, tx, existing.ID, userID); err != nil && !errors.Is(err, store.ErrConflict) {
						return err
					}
				}
				byKey[personFP(upd)] = upd
				results[i] = res
				continue
			}
			// new record (with email: the login user is the plan object, the person then doesn't count)
			if userID == nil && !budget.Take() {
				res.Status = "skipped_plan"
				sum.SkippedPlan++
				results[i] = res
				continue
			}
			if row.Email != "" && userID == nil {
				uid, err := store.CreateUser(ctx, tx, t.ID, nil, row.Email, row.DisplayName(), s.roleFor(row.Email, store.RoleEmployee))
				if err != nil {
					return err
				}
				userID = &uid
			}
			in.UserID = userID
			created, err := store.InsertFamilyPerson(ctx, tx, t.ID, in)
			if errors.Is(err, store.ErrDuplicatePerson) {
				res.Status, res.Errors = "error", append(res.Errors, "duplicate_person")
				sum.Errors++
				results[i] = res
				continue
			} else if err != nil {
				return err
			}
			byKey[personFP(created)] = created
			if userID != nil {
				byUser[*userID] = created
			}
			res.Status = "new"
			sum.Created++
			results[i] = res
		}
		for _, res := range results {
			if len(res.Warnings) > 0 {
				sum.Warnings++
			}
		}
		if dryRun {
			return errDryRun
		}
		return nil
	})
	if errors.Is(err, errDryRun) {
		err = nil
	}
	return results, sum, err
}

// mergeImported overwrites the person's base data with the non-empty imported values; reports a change.
func mergeImported(p *store.FamilyPerson, in store.FamilyPerson) bool {
	changed := false
	set := func(dst *string, v string) {
		if v != "" && strings.TrimSpace(*dst) != v {
			*dst, changed = v, true
		}
	}
	set(&p.GivenName, in.GivenName)
	set(&p.MiddleName, in.MiddleName)
	set(&p.Surname, in.Surname)
	set(&p.MaidenName, in.MaidenName)
	set(&p.Residence, in.Residence)
	set(&p.Profession, in.Profession)
	set(&p.Species, in.Species)
	if in.Gender != "" && in.Gender != family.GenderNeutral && p.Gender != in.Gender {
		p.Gender, changed = in.Gender, true
	}
	setDate := func(dst **family.PDate, v *family.PDate) {
		if v != nil && (*dst == nil || **dst != *v) {
			*dst, changed = v, true
		}
	}
	setDate(&p.Birth, in.Birth)
	setDate(&p.Death, in.Death)
	if in.Deceased && !p.Deceased {
		p.Deceased, changed = true, true
	}
	return changed
}
