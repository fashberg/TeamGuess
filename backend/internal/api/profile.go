package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Profile maintenance in tenants with authMode "manual":
//   - self-service (all fields) always – without SSO there is no external profile to edit
//   - uploading your own photo always
//   - org admins maintain data and photos of all people in their tenant

// profileEditable: employees may edit their own master data.
// Demo tenants: never (guests have no profile, the fictional directory is maintained by "Generate demo data").
func profileEditable(t store.Tenant) bool {
	return t.Settings.IsManual() && !t.Settings.Demo
}

// photoUploadAllowed: upload your own photo (manual tenants always; with Entra it comes from Microsoft 365).
// Demo tenants: never (guests have no photo).
func photoUploadAllowed(t store.Tenant) bool { return t.Settings.IsManual() && !t.Settings.Demo }

type profileView struct {
	Email        string     `json:"email"`
	GivenName    string     `json:"givenName"`
	Surname      string     `json:"surname"`
	JobTitle     string     `json:"jobTitle"`
	Department   string     `json:"department"`  // input form: all departments with the tenant's separator
	Departments  []string   `json:"departments"` // all departments, primary first
	Location     string     `json:"location"`
	HireDate     *string    `json:"hireDate"` // YYYY-MM-DD
	ManagerID    *uuid.UUID `json:"managerId"`
	ManagerName  *string    `json:"managerName"`
	ManagerEmail *string    `json:"managerEmail"`
	Photo        *string    `json:"photo"`
	Complete     bool       `json:"complete"`
}

// viewProfile: sep is the tenant's department separator (for the "department" form field).
func viewProfile(ctx context.Context, tx pgx.Tx, u store.User, sep string) profileView {
	d := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	v := profileView{Email: store.VisibleEmail(u.Email), GivenName: d(u.GivenName), Surname: d(u.Surname), JobTitle: d(u.JobTitle),
		Department: directory.JoinDepartments(u.Departments, sep), Departments: orEmpty(u.Departments), Location: d(u.Location), ManagerID: u.ManagerID, ManagerName: u.ManagerName,
		Photo: u.PhotoKey, Complete: u.ProfileComplete()}
	if u.HireDate != nil {
		s := u.HireDate.Format("2006-01-02")
		v.HireDate = &s
	}
	if u.ManagerID != nil {
		if m, err := store.GetUser(ctx, tx, *u.ManagerID); err == nil {
			v.ManagerEmail = &m.Email
		}
	}
	return v
}

// profileInput: request body for self-service and admin maintenance.
type profileInput struct {
	GivenName    string  `json:"givenName"`
	Surname      string  `json:"surname"`
	JobTitle     string  `json:"jobTitle"`
	Department   string  `json:"department"`
	Location     string  `json:"location"`
	HireDate     string  `json:"hireDate"`
	ManagerID    *string `json:"managerId"`    // missing = unchanged, "" = remove
	ManagerEmail *string `json:"managerEmail"` // alternative to the ID
	Email        *string `json:"email"`        // admins only: correct the login email
}

type fieldErrors struct{ codes []string }

func (e fieldErrors) Error() string { return "invalid_profile: " + strings.Join(e.codes, ",") }

// resolveProfile validates the input and resolves the manager (ID or email) within the tenant.
// sep: the tenant's department separator ("" = off) – the first department is the primary one.
func resolveProfile(ctx context.Context, tx pgx.Tx, tenantID, self uuid.UUID, sep string, in profileInput) (store.Profile, error) {
	trim := strings.TrimSpace
	p := store.Profile{GivenName: trim(in.GivenName), Surname: trim(in.Surname), JobTitle: trim(in.JobTitle),
		Departments: directory.SplitDepartments(in.Department, sep), Location: trim(in.Location)}
	codes := directory.ValidateProfile(directory.ProfileInput{GivenName: p.GivenName, Surname: p.Surname, JobTitle: p.JobTitle,
		Department: directory.JoinDepartments(p.Departments, sep), Location: p.Location})
	// start date is optional ("at the company since" questions only use people who have one)
	if trim(in.HireDate) != "" {
		if d, err := directory.ParseDate(in.HireDate); err != nil {
			codes = append(codes, "invalid_hire_date")
		} else {
			p.HireDate = &d
		}
	}
	switch {
	case in.ManagerID != nil && trim(*in.ManagerID) != "":
		p.SetManager = true
		id, err := uuid.Parse(trim(*in.ManagerID))
		if err == nil {
			_, err = store.GetUser(ctx, tx, id)
		}
		if err != nil || id == self {
			codes = append(codes, "invalid_manager")
		} else {
			p.ManagerID = &id
		}
	case in.ManagerEmail != nil && trim(*in.ManagerEmail) != "":
		p.SetManager = true
		m, err := store.GetUserByEmail(ctx, tx, tenantID, trim(*in.ManagerEmail))
		if errors.Is(err, store.ErrNotFound) || (err == nil && m.ID == self) {
			codes = append(codes, "invalid_manager")
		} else if err != nil {
			return p, err
		} else {
			p.ManagerID = &m.ID
		}
	case in.ManagerID != nil || in.ManagerEmail != nil:
		p.SetManager = true // explicitly empty → remove
	}
	if len(codes) > 0 {
		return p, fieldErrors{codes}
	}
	return p, nil
}

func (s *Server) writeProfileErr(w http.ResponseWriter, r *http.Request, err error) {
	var fe fieldErrors
	if errors.As(err, &fe) {
		writeJSON(w, 400, map[string]any{"error": "invalid_profile", "fields": fe.codes})
		return
	}
	s.fail(w, r, err)
}

// ---- Self-service ----

func (s *Server) myProfile(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var v profileView
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUser(r.Context(), tx, p.UserID)
		if err == nil {
			v = viewProfile(r.Context(), tx, u, t.Settings.DepartmentSeparator)
		}
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"profile": v, "editable": profileEditable(t), "photoUpload": photoUploadAllowed(t)})
}

func (s *Server) profileOptions(w http.ResponseWriter, r *http.Request) {
	s.writeProfileOptions(w, r, tenantFrom(r.Context()).ID)
}

// adminProfileOptions: GET /api/admin/profile-options?tenant= – pick lists of the managed tenant
// (this lets super admins edit profiles of other tenants with their departments/titles/locations).
func (s *Server) adminProfileOptions(w http.ResponseWriter, r *http.Request) {
	id, ok := adminTenantID(r)
	if !ok {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	s.writeProfileOptions(w, r, id)
}

func (s *Server) writeProfileOptions(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID) {
	var deps, titles, locs []string
	err := s.DB.InTenant(r.Context(), tenantID, func(tx pgx.Tx) error {
		var e error
		deps, titles, locs, e = store.ProfileOptions(r.Context(), tx)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sep := "" // the tenant's department separator (form hint "separate multiple departments with ;")
	if t, err := s.tenant(r.Context(), tenantID); err == nil {
		sep = t.Settings.DepartmentSeparator
	}
	writeJSON(w, 200, map[string]any{"departments": orEmpty(deps), "jobTitles": orEmpty(titles), "locations": orEmpty(locs),
		"departmentSeparator": sep})
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *Server) putMyProfile(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if !profileEditable(t) {
		writeErr(w, http.StatusForbidden, "profile_not_editable")
		return
	}
	var in profileInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	in.Email = nil // only an admin changes the login email
	s.saveProfile(w, r, t, p.UserID, in)
}

// saveProfile validates, saves and responds with the new profile.
func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request, t store.Tenant, userID uuid.UUID, in profileInput) {
	var v profileView
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		prof, err := resolveProfile(r.Context(), tx, t.ID, userID, t.Settings.DepartmentSeparator, in)
		if err != nil {
			return err
		}
		if in.Email != nil {
			email := strings.ToLower(strings.TrimSpace(*in.Email))
			if !directory.ValidEmail(email) || !store.HasMailbox(email) {
				return fieldErrors{[]string{"invalid_email"}}
			}
			if other, err := store.GetUserByEmail(r.Context(), tx, t.ID, email); err == nil && other.ID != userID {
				return fieldErrors{[]string{"email_exists"}}
			}
			if err := store.SetUserEmail(r.Context(), tx, userID, email); err != nil {
				return err
			}
		}
		if err := store.SaveProfile(r.Context(), tx, t.ID, userID, prof); err != nil {
			return err
		}
		u, err := store.GetUser(r.Context(), tx, userID)
		if err == nil {
			v = viewProfile(r.Context(), tx, u, t.Settings.DepartmentSeparator)
		}
		return err
	})
	if err != nil {
		s.writeProfileErr(w, r, err)
		return
	}
	s.Engine.InvalidateDirectory(t.ID)
	writeJSON(w, 200, map[string]any{"profile": v, "editable": profileEditable(t), "photoUpload": photoUploadAllowed(t)})
}

func (s *Server) putMyPhoto(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if !photoUploadAllowed(t) {
		writeErr(w, http.StatusForbidden, "photo_not_allowed")
		return
	}
	s.savePhoto(w, r, t, p.UserID)
}

func (s *Server) deleteMyPhoto(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if !photoUploadAllowed(t) {
		writeErr(w, http.StatusForbidden, "photo_not_allowed")
		return
	}
	s.removePhoto(w, r, t, p.UserID)
}

// savePhoto: multipart "file" (max. 8 MB) + optional "crop" → square 512 px JPEG without metadata; the original
// (oriented, ≤ 2000 px) is kept next to it for later re-cropping (photo_crop.go).
func (s *Server) savePhoto(w http.ResponseWriter, r *http.Request, t store.Tenant, userID uuid.UUID) {
	img, ok := readPhotoUpload(w, r)
	if !ok {
		return
	}
	auto := s.applyAutoCrop(r, t, &img)
	key := storage.VersionedPhotoKey(t.ID, userID)
	if err := storage.PutPhoto(r.Context(), s.Storage, key, img, true); err != nil {
		s.fail(w, r, err)
		return
	}
	old, err := s.swapPhotoKey(r.Context(), t.ID, userID, &key)
	if err != nil {
		_ = storage.DeletePhoto(r.Context(), s.Storage, key)
		s.fail(w, r, err)
		return
	}
	s.deleteOldPhoto(r.Context(), t.ID, old, key)
	s.photoUploaded(r.Context(), t.ID, key, auto)
	s.Engine.InvalidateDirectory(t.ID)
	writeJSON(w, 200, map[string]any{"photo": key})
}

func (s *Server) removePhoto(w http.ResponseWriter, r *http.Request, t store.Tenant, userID uuid.UUID) {
	old, err := s.swapPhotoKey(r.Context(), t.ID, userID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.deleteOldPhoto(r.Context(), t.ID, old, "")
	s.Engine.InvalidateDirectory(t.ID)
	writeJSON(w, 200, map[string]any{"photo": nil})
}

func (s *Server) swapPhotoKey(ctx context.Context, tenantID, userID uuid.UUID, key *string) (*string, error) {
	var old *string
	err := s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		u, err := store.GetUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		old = u.SourcePhotoKey() // never the admin's override photo
		return store.SetPhotoKey(ctx, tx, userID, key)
	})
	return old, err
}

// deleteOldPhoto removes the previous file with its original and crop sidecar (only photos of this tenant).
func (s *Server) deleteOldPhoto(ctx context.Context, tenantID uuid.UUID, old *string, current string) {
	if old == nil || *old == current || !strings.HasPrefix(*old, tenantID.String()+"/photos/") {
		return
	}
	if err := storage.DeletePhoto(ctx, s.Storage, *old); err != nil {
		slog.Debug("old photo delete", "key", *old, "err", err)
	}
}

// ---- Admin ----

// adminManualUser loads the person {id} in the (managed) tenant; manual tenants only.
func (s *Server) adminManualUser(w http.ResponseWriter, r *http.Request) (store.Tenant, store.User, bool) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return t, store.User{}, false
	}
	if !t.Settings.IsManual() {
		writeErr(w, 400, "not_manual_tenant")
		return t, store.User{}, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return t, store.User{}, false
	}
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return t, u, false
	}
	return t, u, true
}

func (s *Server) adminGetUserProfile(w http.ResponseWriter, r *http.Request) {
	t, u, ok := s.adminManualUser(w, r)
	if !ok {
		return
	}
	var v profileView
	_ = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		v = viewProfile(r.Context(), tx, u, t.Settings.DepartmentSeparator)
		return nil
	})
	writeJSON(w, 200, map[string]any{"profile": v})
}

func (s *Server) adminPutUserProfile(w http.ResponseWriter, r *http.Request) {
	t, u, ok := s.adminManualUser(w, r)
	if !ok {
		return
	}
	if u.Role == store.RoleSuperAdmin && !principal(r).IsSuperAdmin() {
		writeErr(w, http.StatusForbidden, "role_not_allowed")
		return
	}
	var in profileInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	s.saveProfile(w, r, t, u.ID, in)
}

func (s *Server) adminPutUserPhoto(w http.ResponseWriter, r *http.Request) {
	t, u, ok := s.adminManualUser(w, r)
	if !ok {
		return
	}
	s.savePhoto(w, r, t, u.ID)
}

func (s *Server) adminDeleteUserPhoto(w http.ResponseWriter, r *http.Request) {
	t, u, ok := s.adminManualUser(w, r)
	if !ok {
		return
	}
	s.removePhoto(w, r, t, u.ID)
}

// readPhotoUpload reads and normalizes the multipart "file" plus the optional form field "crop" ({"x","y","size"} in
// pixels of the uploaded image; missing = centered square); on errors it has already responded.
func readPhotoUpload(w http.ResponseWriter, r *http.Request) (storage.PreparedPhoto, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20+64<<10)
	file, _, err := r.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "file_too_large")
			return storage.PreparedPhoto{}, false
		}
		writeErr(w, 400, "file_missing")
		return storage.PreparedPhoto{}, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
	if err != nil || len(data) > 8<<20 {
		writeErr(w, http.StatusRequestEntityTooLarge, "file_too_large")
		return storage.PreparedPhoto{}, false
	}
	var crop *storage.PhotoCrop
	if raw := r.FormValue("crop"); raw != "" {
		var c storage.PhotoCrop
		if err := json.Unmarshal([]byte(raw), &c); err != nil || c.Size <= 0 {
			writeErr(w, 400, "bad_crop")
			return storage.PreparedPhoto{}, false
		}
		crop = &c
	}
	img, err := storage.PreparePhoto(data, crop)
	switch {
	case errors.Is(err, storage.ErrImagePlaceholder):
		writeErr(w, 400, "photo_placeholder")
		return img, false
	case errors.Is(err, storage.ErrImageTooLarge):
		writeErr(w, 400, "image_too_large")
		return img, false
	case err != nil:
		writeErr(w, 400, "invalid_image")
		return img, false
	}
	return img, true
}
