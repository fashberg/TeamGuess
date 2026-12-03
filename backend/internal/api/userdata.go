package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// User data view + manual overrides (admins): all data fields of all people of a tenant; per person the
// directory fields can be overridden – overrides win over the Graph/Entra sync, the XLSX import and
// self-edits (see store/overrides.go).

// API field names ↔ override keys in users.overrides
var overrideFields = map[string]string{
	"displayName": store.OvDisplayName, "givenName": store.OvGivenName, "surname": store.OvSurname,
	"departments": store.OvDepartments, "jobTitle": store.OvJobTitle, "managerId": store.OvManager,
	"location": store.OvLocation, "hireDate": store.OvHireDate, "shortCode": store.OvShortCode, "photo": store.OvPhoto,
	"gender": store.OvGender,
}

func apiField(key string) string {
	for f, k := range overrideFields {
		if k == key {
			return f
		}
	}
	return key
}

type userDataView struct {
	ID                uuid.UUID  `json:"id"`
	Email             string     `json:"email"`
	UPN               *string    `json:"upn"`
	DisplayName       string     `json:"displayName"`
	GivenName         *string    `json:"givenName"`
	Surname           *string    `json:"surname"`
	Departments       []string   `json:"departments"`
	JobTitle          *string    `json:"jobTitle"`
	ManagerID         *uuid.UUID `json:"managerId"`
	ManagerName       *string    `json:"managerName"`
	Location          *string    `json:"location"`
	HireDate          *string    `json:"hireDate"` // YYYY-MM-DD
	ShortCode         string     `json:"shortCode,omitempty"`
	Role              string     `json:"role"`
	AccountEnabled    bool       `json:"accountEnabled"`
	UserOptOut        bool       `json:"userOptOut"`
	AdminOptOut       bool       `json:"adminOptOut"`
	LeaderboardHidden bool       `json:"leaderboardHidden"`
	Newbie            bool       `json:"newbie"`
	LastActiveAt      *time.Time `json:"lastActiveAt"`
	CreatedAt         time.Time  `json:"createdAt"`
	Photo             *string    `json:"photo"`
	Source            string     `json:"source"`     // entra | seed | xlsx | manual
	Overridden        []string   `json:"overridden"` // API field names with an admin override
	// effective gender + source (override | photo | name | unknown) – company edition, admins/moderators only
	GenderInfo *store.GenderInfo `json:"genderInfo,omitempty"`
}

func dateStr(d *time.Time) *string {
	if d == nil {
		return nil
	}
	s := d.Format("2006-01-02")
	return &s
}

func viewUserData(t store.Tenant, u store.UserDataRow, now time.Time) userDataView {
	v := userDataView{ID: u.ID, Email: store.VisibleEmail(u.Email), UPN: u.UPN, DisplayName: u.DisplayName, GivenName: u.GivenName, Surname: u.Surname,
		Departments: orEmpty(u.Departments), JobTitle: u.JobTitle, ManagerID: u.ManagerID, ManagerName: u.ManagerName,
		Location: u.Location, HireDate: dateStr(u.HireDate), Role: u.Role, AccountEnabled: u.AccountEnabled,
		UserOptOut: u.UserOptOut, AdminOptOut: u.AdminOptOut, LeaderboardHidden: u.LeaderboardHidden,
		Newbie: game.IsNewbie(u.HireDate, now), LastActiveAt: u.LastActiveAt, CreatedAt: u.CreatedAt, Photo: u.PhotoKey,
		Source: u.Source(), Overridden: []string{}}
	if t.Edition != store.EditionFamily {
		gi := u.Gender()
		v.GenderInfo = &gi
	}
	if t.Settings.Shortcodes {
		code := u.UPN
		if s, ok := store.OverrideString(u.Overrides, store.OvShortCode); ok {
			code = &s
		}
		v.ShortCode = game.ShortCode(code)
	}
	for k := range u.Overrides {
		v.Overridden = append(v.Overridden, apiField(k))
	}
	sort.Strings(v.Overridden)
	return v
}

// adminUserData: GET /api/admin/tenants/{id}/userdata – all people of the tenant with all data fields
// (super admins: every tenant, tenant admins: their own). Search/sort/paging happen in the client (~1000 people).
func (s *Server) adminUserData(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	p := principal(r)
	if err != nil || (!p.IsSuperAdmin() && id != p.TenantID) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var rows []store.UserDataRow
	if err := s.DB.InTenant(r.Context(), id, func(tx pgx.Tx) error {
		var e error
		rows, e = store.ListUserData(r.Context(), tx)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	now := time.Now()
	out := make([]userDataView, 0, len(rows))
	for _, u := range rows {
		out = append(out, viewUserData(t, u, now))
	}
	writeJSON(w, 200, map[string]any{"users": out, "shortcodes": t.Settings.Shortcodes, "authMode": authModeOf(t)})
}

// overrideValues: resolved field values (API names) for the override dialog.
type overrideValues struct {
	DisplayName *string    `json:"displayName,omitempty"`
	GivenName   *string    `json:"givenName,omitempty"`
	Surname     *string    `json:"surname,omitempty"`
	Departments []string   `json:"departments,omitempty"`
	JobTitle    *string    `json:"jobTitle,omitempty"`
	ManagerID   *uuid.UUID `json:"managerId,omitempty"`
	ManagerName *string    `json:"managerName,omitempty"`
	Location    *string    `json:"location,omitempty"`
	HireDate    *string    `json:"hireDate,omitempty"`
	ShortCode   *string    `json:"shortCode,omitempty"`
	Photo       *string    `json:"photo,omitempty"`
}

// resolveValues turns raw override/snapshot JSON into display values (department and manager names).
func resolveValues(ctx context.Context, tx pgx.Tx, raw map[string]json.RawMessage) overrideValues {
	var v overrideValues
	str := func(k string) *string {
		if s, ok := store.OverrideString(raw, k); ok && s != "" {
			return &s
		}
		return nil
	}
	v.DisplayName, v.GivenName, v.Surname = str(store.OvDisplayName), str(store.OvGivenName), str(store.OvSurname)
	v.JobTitle, v.Location, v.ShortCode, v.Photo = str(store.OvJobTitle), str(store.OvLocation), str(store.OvShortCode), str(store.OvPhoto)
	if d := str(store.OvHireDate); d != nil && len(*d) >= 10 {
		x := (*d)[:10]
		v.HireDate = &x
	}
	if raw, ok := raw[store.OvDepartments]; ok {
		var ids []uuid.UUID
		_ = json.Unmarshal(raw, &ids)
		v.Departments, _ = store.DepartmentNames(ctx, tx, ids)
	}
	if m := str(store.OvManager); m != nil {
		if id, err := uuid.Parse(*m); err == nil {
			v.ManagerID = &id
			if n := store.UserName(ctx, tx, id); n != "" {
				v.ManagerName = &n
			}
		}
	}
	return v
}

// adminUserOverrides: GET /api/admin/users/{id}/overrides?tenant= – current values, imported values and overrides.
func (s *Server) adminUserOverrides(w http.ResponseWriter, r *http.Request) {
	t, id, ok := s.overrideTarget(w, r)
	if !ok {
		return
	}
	var resp map[string]any
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUserData(r.Context(), tx, id)
		if err != nil {
			return err
		}
		resp = s.overrideResponse(r.Context(), tx, t, u)
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, resp)
}

func (s *Server) overrideResponse(ctx context.Context, tx pgx.Tx, t store.Tenant, u store.UserDataRow) map[string]any {
	// imported = the source value: snapshot for overridden fields, otherwise the effective value
	cur := map[string]json.RawMessage{}
	put := func(k string, v any) {
		b, _ := json.Marshal(v)
		cur[k] = b
	}
	put(store.OvDisplayName, u.DisplayName)
	put(store.OvGivenName, u.GivenName)
	put(store.OvSurname, u.Surname)
	put(store.OvJobTitle, u.JobTitle)
	put(store.OvLocation, u.Location)
	put(store.OvHireDate, dateStr(u.HireDate))
	put(store.OvManager, u.ManagerID)
	put(store.OvPhoto, u.PhotoKey)
	var deptIDs []uuid.UUID
	_ = tx.QueryRow(ctx, `SELECT CASE WHEN department_id IS NULL THEN '{}'::uuid[] ELSE ARRAY[department_id] || extra_department_ids END
		FROM users WHERE id=$1`, u.ID).Scan(&deptIDs)
	put(store.OvDepartments, deptIDs)
	put(store.OvShortCode, directory.ShortCode(deref(u.UPN)))
	for k := range u.Overrides {
		if v, ok := u.Imported[k]; ok {
			cur[k] = v
		} else if k != store.OvShortCode {
			delete(cur, k) // unknown (should not happen: overriding snapshots the source value)
		}
	}
	if _, ok := u.Overrides[store.OvShortCode]; ok {
		put(store.OvShortCode, directory.ShortCode(deref(u.UPN))) // short code source is always the UPN
	}
	sep := t.Settings.DepartmentSeparator
	gi := u.Gender()
	autoG, autoSrc := store.ResolveGender("", gi.Photo, gi.Name) // value without the override
	return map[string]any{
		"genderAuto":          map[string]string{"gender": autoG, "source": autoSrc},
		"user":                viewUserData(t, u, time.Now()),
		"imported":            resolveValues(ctx, tx, cur),
		"overrides":           resolveValues(ctx, tx, u.Overrides),
		"overridden":          viewUserData(t, u, time.Now()).Overridden,
		"shortcodes":          t.Settings.Shortcodes,
		"departmentSeparator": sep,
	}
}

// overrideTarget: tenant (?tenant=) and person {id}; tenant admins may not override super admins.
func (s *Server) overrideTarget(w http.ResponseWriter, r *http.Request) (store.Tenant, uuid.UUID, bool) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return t, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return t, uuid.Nil, false
	}
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return t, uuid.Nil, false
	}
	if u.Role == store.RoleSuperAdmin && !principal(r).IsSuperAdmin() && r.Method != http.MethodGet {
		writeErr(w, http.StatusForbidden, "role_not_allowed")
		return t, uuid.Nil, false
	}
	return t, id, true
}

type overrideErr struct{ code string }

func (e overrideErr) Error() string { return e.code }

// parseOverrides validates the sent fields (key present = overridden) and converts them to store values.
func parseOverrides(ctx context.Context, tx pgx.Tx, t store.Tenant, userID uuid.UUID, in map[string]json.RawMessage) (map[string]any, error) {
	out := map[string]any{}
	optString := func(raw json.RawMessage, max int) (*string, error) {
		var s *string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, overrideErr{"bad_request"}
		}
		if s == nil {
			return nil, nil
		}
		v := strings.TrimSpace(*s)
		if v == "" {
			return nil, nil
		}
		if len([]rune(v)) > max {
			return nil, overrideErr{"too_long"}
		}
		return &v, nil
	}
	for field, raw := range in {
		key, ok := overrideFields[field]
		if !ok || key == store.OvPhoto {
			return nil, overrideErr{"unknown_field"}
		}
		switch key {
		case store.OvDisplayName:
			v, err := optString(raw, 200)
			if err != nil {
				return nil, err
			}
			if v == nil {
				return nil, overrideErr{"display_name_required"}
			}
			out[key] = *v
		case store.OvGivenName, store.OvSurname, store.OvJobTitle, store.OvLocation:
			v, err := optString(raw, 200)
			if err != nil {
				return nil, err
			}
			out[key] = v
		case store.OvGender: // m | f | x (x = explicitly unknown); to remove the override, omit the field
			v, err := optString(raw, 1)
			if err != nil || v == nil || !directory.ValidGender(*v) {
				return nil, overrideErr{"invalid_gender"}
			}
			out[key] = *v
		case store.OvHireDate:
			v, err := optString(raw, 10)
			if err != nil {
				return nil, overrideErr{"invalid_date"}
			}
			if v != nil {
				d, err := time.Parse("2006-01-02", *v)
				if err != nil || d.Year() < 1900 || d.After(time.Now().AddDate(1, 0, 0)) {
					return nil, overrideErr{"invalid_date"}
				}
			}
			out[key] = v
		case store.OvShortCode:
			v, err := optString(raw, 20)
			if err != nil {
				return nil, err
			}
			code := ""
			if v != nil {
				if code = directory.ShortCode(*v); code == "" || strings.Contains(*v, "@") {
					return nil, overrideErr{"invalid_short_code"}
				}
			}
			out[key] = code // "" = no short code
		case store.OvManager:
			v, err := optString(raw, 64)
			if err != nil {
				return nil, err
			}
			if v == nil {
				out[key] = nil
				continue
			}
			mgr, err := uuid.Parse(*v)
			if err != nil || mgr == userID {
				return nil, overrideErr{"invalid_manager"}
			}
			if _, err := store.GetUser(ctx, tx, mgr); err != nil { // RLS: only people of this tenant
				return nil, overrideErr{"invalid_manager"}
			}
			out[key] = mgr.String()
		case store.OvDepartments:
			// list (primary first) or one string in the tenant's multi-department format ("A; B")
			var names []string
			if err := json.Unmarshal(raw, &names); err != nil {
				var one *string
				if err := json.Unmarshal(raw, &one); err != nil {
					return nil, overrideErr{"bad_request"}
				}
				if one != nil {
					names = directory.SplitDepartments(*one, t.Settings.DepartmentSeparator)
				}
			}
			clean := []string{}
			for _, n := range names {
				n = strings.TrimSpace(n)
				if n != "" && !slices.Contains(clean, n) {
					if len([]rune(n)) > 200 {
						return nil, overrideErr{"too_long"}
					}
					clean = append(clean, n)
				}
			}
			primary, extras, err := store.ResolveDepartments(ctx, tx, t.ID, clean, nil)
			if err != nil {
				return nil, err
			}
			ids := []uuid.UUID{}
			if primary != nil {
				ids = append(append(ids, *primary), extras...)
			}
			out[key] = ids
		}
	}
	return out, nil
}

// adminPutUserOverrides: PUT /api/admin/users/{id}/overrides?tenant= {"fields": {...}} – replaces the
// overrides (sent keys = overridden; missing keys → imported value again). The photo override stays
// (own endpoints).
func (s *Server) adminPutUserOverrides(w http.ResponseWriter, r *http.Request) {
	t, id, ok := s.overrideTarget(w, r)
	if !ok {
		return
	}
	var in struct {
		Fields map[string]json.RawMessage `json:"fields"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var resp map[string]any
	var changed []string
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		ov, err := parseOverrides(r.Context(), tx, t, id, in.Fields)
		if err != nil {
			return err
		}
		cur, err := store.UserOverrides(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if photo, ok := cur[store.OvPhoto]; ok {
			ov[store.OvPhoto] = photo
		}
		changed = diffKeys(cur, ov)
		if err := store.SetOverrides(r.Context(), tx, id, ov); err != nil {
			return err
		}
		u, err := store.GetUserData(r.Context(), tx, id)
		if err != nil {
			return err
		}
		resp = s.overrideResponse(r.Context(), tx, t, u)
		return nil
	})
	var oe overrideErr
	if errors.As(err, &oe) {
		writeErr(w, 400, oe.code)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Engine.InvalidateDirectory(t.ID)
	via := "dialog"
	if _, internal := r.Context().Value(internalPrincipalKey{}).(auth.Principal); internal {
		via = "mcp" // set_user_overrides (mcp_userdata.go)
	}
	logOverridesChanged(r.Context(), t, id, principal(r).UserID, changed, resp["overridden"].([]string), via)
	writeJSON(w, 200, resp)
}

// logOverridesChanged: audit line for changed overrides of one person (dialog, XLSX import, MCP).
func logOverridesChanged(ctx context.Context, t store.Tenant, user, by uuid.UUID, changed, overridden []string, via string) {
	slog.InfoContext(ctx, "audit: user overrides changed", "tenant", t.Slug, "user", user, "by", by, "fields", changed,
		"overridden", overridden, "via", via)
}

// overriddenFields: API field names of the overridden fields (sorted) – like userDataView.Overridden.
func overriddenFields(ov map[string]any) []string {
	out := []string{}
	for k := range ov {
		out = append(out, apiField(k))
	}
	sort.Strings(out)
	return out
}

// diffKeys: keys added, removed or changed between the old and new overrides (audit log).
func diffKeys(old map[string]json.RawMessage, next map[string]any) []string {
	out := []string{}
	for k, v := range next {
		b, _ := json.Marshal(v)
		if o, ok := old[k]; !ok || string(o) != string(b) {
			out = append(out, apiField(k))
		}
	}
	for k := range old {
		if _, ok := next[k]; !ok {
			out = append(out, apiField(k))
		}
	}
	sort.Strings(out)
	return out
}

// adminPutOverridePhoto: POST /api/admin/users/{id}/overrides/photo?tenant= (multipart "file") – photo
// override that neither the Graph sync nor the person's own upload replaces.
func (s *Server) adminPostOverridePhoto(w http.ResponseWriter, r *http.Request) {
	t, id, ok := s.overrideTarget(w, r)
	if !ok {
		return
	}
	img, ok := readPhotoUpload(w, r)
	if !ok {
		return
	}
	auto := s.applyAutoCrop(r, t, &img)
	key := storage.VersionedPhotoKey(t.ID, id)
	// override photos have no crop editor → no original kept (data minimization)
	if err := storage.PutPhoto(r.Context(), s.Storage, key, img, false); err != nil {
		s.fail(w, r, err)
		return
	}
	s.photoUploaded(r.Context(), t.ID, key, auto)
	s.setPhotoOverride(w, r, t, id, &key, true)
}

// adminPutOverridePhoto: PUT /api/admin/users/{id}/overrides/photo?tenant= {"mode": "pin"|"none"|"imported"}:
// pin = keep the current photo (copy, the sync can't replace it), none = no photo, imported = remove the override.
func (s *Server) adminPutOverridePhoto(w http.ResponseWriter, r *http.Request) {
	t, id, ok := s.overrideTarget(w, r)
	if !ok {
		return
	}
	var in struct {
		Mode string `json:"mode"`
	}
	if err := decode(r, &in); err != nil || !oneOf(in.Mode, "pin", "none", "imported") {
		writeErr(w, 400, "bad_request")
		return
	}
	switch in.Mode {
	case "none":
		s.setPhotoOverride(w, r, t, id, nil, true)
	case "imported":
		s.setPhotoOverride(w, r, t, id, nil, false)
	case "pin":
		var cur *string
		_ = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
			u, err := store.GetUser(r.Context(), tx, id)
			cur = u.PhotoKey
			return err
		})
		if cur == nil {
			s.setPhotoOverride(w, r, t, id, nil, true)
			return
		}
		// copy: the Graph sync rewrites the file under its fixed key
		rc, _, _, err := s.Storage.Get(r.Context(), *cur)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		data, err := io.ReadAll(io.LimitReader(rc, 16<<20))
		rc.Close()
		if err != nil {
			s.fail(w, r, err)
			return
		}
		key := storage.VersionedPhotoKey(t.ID, id)
		if err := s.Storage.Put(r.Context(), key, data, "image/jpeg"); err != nil {
			s.fail(w, r, err)
			return
		}
		s.setPhotoOverride(w, r, t, id, &key, true)
	}
}

// setPhotoOverride sets (set=true; key nil = "no photo") or removes (set=false) the photo override and deletes
// the previous override file.
func (s *Server) setPhotoOverride(w http.ResponseWriter, r *http.Request, t store.Tenant, id uuid.UUID, key *string, set bool) {
	var oldKey string
	var resp map[string]any
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		cur, err := store.UserOverrides(r.Context(), tx, id)
		if err != nil {
			return err
		}
		oldKey, _ = store.OverrideString(cur, store.OvPhoto)
		ov := map[string]any{}
		for k, v := range cur {
			ov[k] = v
		}
		delete(ov, store.OvPhoto)
		if set {
			ov[store.OvPhoto] = key
		}
		if err := store.SetOverrides(r.Context(), tx, id, ov); err != nil {
			return err
		}
		u, err := store.GetUserData(r.Context(), tx, id)
		if err != nil {
			return err
		}
		resp = s.overrideResponse(r.Context(), tx, t, u)
		return nil
	})
	if err != nil {
		if key != nil {
			_ = s.Storage.Delete(r.Context(), *key)
		}
		s.fail(w, r, err)
		return
	}
	// The override file is always an own copy (upload/pin) → delete it unless it is still in use
	if oldKey != "" && (key == nil || *key != oldKey) {
		s.deleteOldPhoto(r.Context(), t.ID, &oldKey, deref(resp["user"].(userDataView).Photo))
	}
	s.Engine.InvalidateDirectory(t.ID)
	slog.InfoContext(r.Context(), "user photo override changed", "tenant", t.Slug, "user", id, "by", principal(r).UserID, "set", set, "photo", key != nil)
	writeJSON(w, 200, resp)
}
