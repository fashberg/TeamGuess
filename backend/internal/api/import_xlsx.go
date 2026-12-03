package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// XLSX import for tenants with authMode "manual": download template, upload file (preview/apply).

const maxImportBytes = 5 << 20

// errDryRun rolls back the import transaction for the preview (same logic as the real import).
var errDryRun = errors.New("dry run")

func (s *Server) importTemplate(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("lang")
	if lang != "en" {
		lang = "de"
	}
	// The tenant's separator (multiple departments) – only for the hint in the template
	sep := ""
	if id, ok := adminTenantID(r); ok {
		if t, err := store.GetTenant(r.Context(), s.DB.Sys, id); err == nil {
			if t.IsFamily() { // family edition: persons sheet
				s.familyImportTemplate(w, lang)
				return
			}
			sep = t.Settings.DepartmentSeparator
		}
	}
	raw, err := directory.Template(lang, sep)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := "teamguess-import-vorlage.xlsx"
	if lang == "en" {
		name = "teamguess-import-template.xlsx"
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

type importRowResult struct {
	Row         int      `json:"row"`
	Email       string   `json:"email"`
	DisplayName string   `json:"displayName"`
	Status      string   `json:"status"` // new | updated | unchanged | error
	Errors      []string `json:"errors,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

type importSummary struct {
	Rows        int `json:"rows"`
	Valid       int `json:"valid"`
	Errors      int `json:"errors"`
	Warnings    int `json:"warnings"`
	Created     int `json:"created"`
	Updated     int `json:"updated"`
	Unchanged   int `json:"unchanged"`
	Deactivated int `json:"deactivated"`
	SkippedPlan int `json:"skippedPlan"` // new people not created because the plan's object limit is reached
	Deleted     int `json:"deleted"`     // rows of soft-deleted people: left untouched (restore them first)

	deactivatedIDs []uuid.UUID // for ending sessions after the commit
}

func (s *Server) importXLSX(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	if !t.Settings.IsManual() {
		writeErr(w, 400, "not_manual_tenant")
		return
	}
	q := r.URL.Query()
	dryRun := q.Get("dryRun") == "1" || q.Get("dryRun") == "true"
	deactivate := q.Get("deactivateMissing") == "1" || q.Get("deactivateMissing") == "true"
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes+64<<10)
	file, hdr, err := r.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "file_too_large")
			return
		}
		writeErr(w, 400, "file_missing")
		return
	}
	defer file.Close()
	if hdr.Size > maxImportBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file_too_large")
		return
	}
	if t.IsFamily() {
		s.importFamilyXLSX(w, r, t, file, dryRun)
		return
	}
	rows, err := directory.ParseXLSX(file)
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
	results, sum, err := s.applyImport(r.Context(), t, rows, deactivate, dryRun)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !dryRun {
		status := fmt.Sprintf("ok (xlsx): %d neu, %d aktualisiert, %d unverändert, %d Fehler, %d deaktiviert",
			sum.Created, sum.Updated, sum.Unchanged, sum.Errors, sum.Deactivated)
		if sum.SkippedPlan > 0 {
			status += fmt.Sprintf(", %d wegen Tarif-Limit übersprungen", sum.SkippedPlan)
		}
		_ = store.SetSyncStatus(r.Context(), s.DB.Sys, t.ID, status)
		s.invalidateTenant(t.ID)
		jobs.AfterDirectoryChange(r.Context(), s.Queue, s.Engine, t.ID)
		slog.InfoContext(r.Context(), "xlsx import", "tenant", t.Slug, "by", principal(r).UserID, "status", status)
	}
	writeJSON(w, 200, map[string]any{"dryRun": dryRun, "deactivateMissing": deactivate, "summary": sum, "rows": results})
}

// applyImport creates or updates by email (roles stay untouched), sets managers in a
// second pass and optionally disables all non-admins not listed. dryRun rolls back.
func (s *Server) applyImport(ctx context.Context, t store.Tenant, rows []directory.ImportRow, deactivate, dryRun bool) ([]importRowResult, importSummary, error) {
	results := make([]importRowResult, len(rows))
	var sum importSummary
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		index, err := store.EmailIndex(ctx, tx)
		if err != nil {
			return err
		}
		budget, err := plans.NewObjectBudget(ctx, tx, t) // plan: existing people keep updating, new ones need capacity
		if err != nil {
			return err
		}
		inFile := map[string]bool{}
		for _, row := range rows {
			if directory.ValidEmail(row.Email) {
				inFile[row.Email] = true
			}
		}
		depts := map[string]uuid.UUID{}
		ids := map[string]uuid.UUID{}
		var keep []uuid.UUID
		for i, row := range rows {
			res := importRowResult{Row: row.Row, Email: row.Email, DisplayName: row.DisplayName(), Errors: row.Errors,
				Warnings: row.Warnings}
			if row.ManagerEmail != "" && !inFile[row.ManagerEmail] && index[row.ManagerEmail] == uuid.Nil {
				res.Warnings = append(res.Warnings, "unknown_manager")
			}
			if row.OK() && importDomainWarning(t, row.Email) {
				res.Warnings = append(res.Warnings, "domain_not_in_tenant")
			}
			if id, ok := index[row.Email]; ok {
				keep = append(keep, id) // don't disable faulty rows either
			}
			if !row.OK() {
				res.Status = "error"
				results[i] = res
				continue
			}
			// Split departments at the tenant's separator (first = primary)
			names := directory.SplitDepartments(row.Department, t.Settings.DepartmentSeparator)
			deptID, extraIDs, err := store.ResolveDepartments(ctx, tx, t.ID, names, depts)
			if err != nil {
				return err
			}
			prof := store.Profile{Source: "xlsx", GivenName: row.GivenName, Surname: row.Surname, JobTitle: row.JobTitle, Departments: names,
				DepartmentID: deptID, ExtraDeptIDs: extraIDs, Location: row.Location, HireDate: row.HireDate}
			if mgr, ok := index[row.ManagerEmail]; ok && row.ManagerEmail != "" {
				prof.ManagerID = &mgr
			}
			// Managers from the same file that don't exist yet follow in the second pass
			prof.SetManager = row.ManagerEmail == "" || prof.ManagerID != nil

			id, exists := index[row.Email]
			overridden := false // admin overrides: always refresh the imported snapshot
			if exists {
				u, err := store.GetUser(ctx, tx, id)
				if err != nil {
					return err
				}
				if u.DeletedAt != nil { // deleted by an admin: the import never brings people back silently
					res.Status = "deleted"
					results[i] = res
					continue
				}
				overridden = len(u.Overrides) > 0
				if u.SameProfile(prof) {
					res.Status = "unchanged"
				} else {
					res.Status = "updated"
				}
			} else {
				role := s.roleFor(row.Email, store.RoleEmployee)
				if role != store.RoleSuperAdmin && !budget.Take() {
					res.Status = "skipped_plan"
					results[i] = res
					continue
				}
				if id, err = store.CreateUser(ctx, tx, t.ID, nil, row.Email, row.DisplayName(), role); err != nil {
					return err
				}
				index[row.Email] = id
				res.Status = "new"
			}
			if res.Status != "unchanged" || overridden {
				if err := store.SaveProfile(ctx, tx, t.ID, id, prof); err != nil {
					return err
				}
			}
			ids[row.Email] = id
			keep = append(keep, id)
			results[i] = res
		}
		// Second pass: managers that were only created in this file
		for i, row := range rows {
			if !row.OK() || row.ManagerEmail == "" || results[i].Status == "skipped_plan" || results[i].Status == "deleted" {
				continue
			}
			mgr, ok := index[row.ManagerEmail]
			if !ok {
				continue
			}
			u, err := store.GetUser(ctx, tx, ids[row.Email])
			if err != nil {
				return err
			}
			if _, ov := u.Overrides[store.OvManager]; ov {
				// manager overridden: only refresh the imported snapshot
				if err := store.SetManager(ctx, tx, u.ID, &mgr); err != nil {
					return err
				}
			} else if u.ManagerID == nil || *u.ManagerID != mgr {
				if err := store.SetManager(ctx, tx, u.ID, &mgr); err != nil {
					return err
				}
				if results[i].Status == "unchanged" {
					results[i].Status = "updated"
				}
			}
		}
		if deactivate {
			off, err := store.DisableUsersExcept(ctx, tx, keep)
			if err != nil {
				return err
			}
			sum.Deactivated, sum.deactivatedIDs = len(off), off
		}
		if dryRun {
			return errDryRun
		}
		return nil
	})
	if err != nil && !errors.Is(err, errDryRun) {
		return nil, sum, err
	}
	if !dryRun { // sign out disabled accounts immediately (end sessions → close WebSockets)
		for _, id := range sum.deactivatedIDs {
			s.Sessions.DestroyUser(ctx, id)
		}
	}
	sum.Rows = len(rows)
	for _, res := range results {
		switch res.Status {
		case "error":
			sum.Errors++
		case "new":
			sum.Created++
		case "updated":
			sum.Updated++
		case "unchanged":
			sum.Unchanged++
		case "skipped_plan":
			sum.SkippedPlan++
		case "deleted":
			sum.Deleted++
		}
		if res.Status != "error" && res.Status != "skipped_plan" {
			sum.Valid++
		}
		if len(res.Warnings) > 0 {
			sum.Warnings++
		}
	}
	return results, sum, nil
}

// importDomainWarning: email domain doesn't match the tenant domains (hint only).
func importDomainWarning(t store.Tenant, email string) bool {
	if t.IsFamily() || len(t.EmailDomains) == 0 || !strings.Contains(email, "@") {
		return false
	}
	d := directory.EmailDomain(email)
	for _, x := range t.EmailDomains {
		if x == d {
			return false
		}
	}
	return true
}
