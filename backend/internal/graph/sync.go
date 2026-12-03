// Package graph loads colleagues (name, department, title, location, groups, managers, photo,
// hire date) from Microsoft Entra ID via Microsoft Graph and imports them according to import rules.
// Tenants without an Entra connection use the "demo directory" (existing accounts).
package graph

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // decoders for Graph photos
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/secret"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

type Syncer struct {
	DB       *db.DB
	Storage  storage.Store
	Box      *secret.Box
	ClientID string // global multi-tenant app (fallback)
	Secret   string
	OnDone   func(tenantID uuid.UUID)
	// OnDisabled: called after commit for accounts disabled by the import (main.go: end sessions →
	// close WebSockets), so disabled people can't keep playing until their next request.
	OnDisabled func(ctx context.Context, userIDs []uuid.UUID)
}

// disabled reports disabled accounts to OnDisabled (if set).
func (s *Syncer) disabled(ctx context.Context, ids []uuid.UUID) {
	if len(ids) > 0 && s.OnDisabled != nil {
		s.OnDisabled(ctx, ids)
	}
}

type Report struct {
	Source      string `json:"source"` // entra | demo
	Candidates  int    `json:"candidates"`
	Users       int    `json:"users"`
	Departments int    `json:"departments"`
	Photos      int    `json:"photos"`
	Disabled    int    `json:"disabled"`
	SkippedPlan int    `json:"skippedPlan"` // new people not created because the plan's object limit is reached
	// SkippedDeleted: finally purged accounts (directory tombstone) – not imported again until readmitted
	SkippedDeleted int `json:"skippedDeleted"`
}

const graphBase = "https://graph.microsoft.com/v1.0"

// ErrConfig: configuration error – retrying the job is pointless until an admin fixes the settings.
var ErrConfig = errors.New("SSO-Konfiguration unvollständig")

func rulesOf(t store.Tenant) directory.Rules {
	rules := directory.Default()
	if t.Settings.ImportRules != nil {
		rules = *t.Settings.ImportRules
	}
	return rules.WithSeparator(t.Settings.DepartmentSeparator)
}

// ---- Graph client ----

func (s *Syncer) client(ctx context.Context, t store.Tenant) (*http.Client, error) {
	if t.EntraTenantID == nil {
		return nil, fmt.Errorf("%w: keine Entra-Tenant-ID hinterlegt", ErrConfig)
	}
	id, sec := s.ClientID, s.Secret
	if t.GraphClientID != nil && t.GraphSecretEnc != nil {
		plain, err := s.Box.Decrypt(*t.GraphSecretEnc)
		if err != nil {
			return nil, fmt.Errorf("Graph-Secret: %w", err)
		}
		id, sec = *t.GraphClientID, plain
	}
	if id == "" || sec == "" {
		return nil, fmt.Errorf("%w: keine Graph-Credentials (eigene App-Registrierung mit Client-ID und Geheimnis eintragen)", ErrConfig)
	}
	cfg := clientcredentials.Config{ClientID: id, ClientSecret: sec,
		TokenURL: "https://login.microsoftonline.com/" + *t.EntraTenantID + "/oauth2/v2.0/token",
		Scopes:   []string{"https://graph.microsoft.com/.default"}}
	return cfg.Client(ctx), nil
}

type graphUser struct {
	ID                string     `json:"id"`
	DisplayName       string     `json:"displayName"`
	GivenName         string     `json:"givenName"`
	Surname           string     `json:"surname"`
	Mail              string     `json:"mail"`
	UserPrincipalName string     `json:"userPrincipalName"`
	Department        string     `json:"department"`
	JobTitle          string     `json:"jobTitle"`
	OfficeLocation    string     `json:"officeLocation"`
	City              string     `json:"city"`
	AccountEnabled    bool       `json:"accountEnabled"`
	UserType          string     `json:"userType"`
	EmployeeHireDate  *time.Time `json:"employeeHireDate"`
	AssignedLicenses  []struct {
		SkuID string `json:"skuId"`
	} `json:"assignedLicenses"`
	CreatedDateTime *time.Time `json:"createdDateTime"`
	Manager         *struct {
		ID string `json:"id"`
	} `json:"manager"`
}

// fetchEntra loads all member accounts and the memberships of the groups named in the rules.
func (s *Syncer) fetchEntra(ctx context.Context, t store.Tenant, rules directory.Rules) ([]directory.Candidate, error) {
	hc, err := s.client(ctx, t)
	if err != nil {
		return nil, err
	}
	var users []graphUser
	next := graphBase + "/users?$select=id,displayName,givenName,surname,mail,userPrincipalName,department,jobTitle," +
		"officeLocation,city,accountEnabled,userType,employeeHireDate,createdDateTime,assignedLicenses&$expand=manager($select=id)&$top=999"
	for next != "" {
		var page struct {
			Value    []graphUser `json:"value"`
			NextLink string      `json:"@odata.nextLink"`
		}
		if err := getJSON(ctx, hc, next, &page); err != nil {
			return nil, err
		}
		users = append(users, page.Value...)
		next = page.NextLink
	}

	memberOf := map[string][]string{}
	exact, prefixes := rules.GroupFilters()
	groups := map[string]string{} // id → name
	for _, name := range exact {
		if err := listGroups(ctx, hc, fmt.Sprintf("displayName eq '%s'", odataEscape(name)), groups); err != nil {
			return nil, err
		}
	}
	for _, p := range prefixes {
		if err := listGroups(ctx, hc, fmt.Sprintf("startswith(displayName,'%s')", odataEscape(p)), groups); err != nil {
			return nil, err
		}
	}
	for gid, gname := range groups {
		next := graphBase + "/groups/" + gid + "/transitiveMembers/microsoft.graph.user?$select=id&$top=999"
		for next != "" {
			var page struct {
				Value []struct {
					ID string `json:"id"`
				} `json:"value"`
				NextLink string `json:"@odata.nextLink"`
			}
			if err := getJSON(ctx, hc, next, &page); err != nil {
				return nil, err
			}
			for _, m := range page.Value {
				memberOf[m.ID] = append(memberOf[m.ID], gname)
			}
			next = page.NextLink
		}
	}

	out := make([]directory.Candidate, 0, len(users))
	for _, u := range users {
		email := u.Mail
		if email == "" {
			email = u.UserPrincipalName
		}
		if u.UserType != "Member" || email == "" || strings.Contains(u.UserPrincipalName, "#EXT#") {
			continue
		}
		loc := u.OfficeLocation
		if loc == "" {
			loc = u.City
		}
		hire := u.EmployeeHireDate
		if hire == nil && u.CreatedDateTime != nil {
			// "with the company since" – fallback: account creation date. Accounts are created 1–15 days before
			// the first working day, which is the first of a month → first of the month after the creation.
			h := StartFromAccountCreation(*u.CreatedDateTime, t.Location())
			hire = &h
		}
		c := directory.Candidate{OID: u.ID, Email: email, UPN: u.UserPrincipalName, DisplayName: u.DisplayName,
			GivenName: u.GivenName, Surname: u.Surname, Department: strings.TrimSpace(u.Department), JobTitle: u.JobTitle,
			Location: loc, Groups: memberOf[u.ID], Enabled: u.AccountEnabled, Licensed: len(u.AssignedLicenses) > 0, HireDate: hire}
		if u.Manager != nil {
			c.ManagerOID = u.Manager.ID
		}
		out = append(out, c)
	}
	return out, nil
}

// StartFromAccountCreation: estimated first working day for an account created at `created` (no employeeHireDate
// in Entra) – the first day of the following month in the tenant's time zone, as UTC midnight of that date.
// Admin overrides of the hire date still win (store.UpsertUser keeps overridden values).
func StartFromAccountCreation(created time.Time, loc *time.Location) time.Time {
	c := created.In(loc)
	return time.Date(c.Year(), c.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

func listGroups(ctx context.Context, hc *http.Client, filter string, into map[string]string) error {
	next := graphBase + "/groups?$select=id,displayName&$top=999&$filter=" + url.QueryEscape(filter)
	for next != "" {
		var page struct {
			Value []struct {
				ID          string `json:"id"`
				DisplayName string `json:"displayName"`
			} `json:"value"`
			NextLink string `json:"@odata.nextLink"`
		}
		if err := getJSON(ctx, hc, next, &page); err != nil {
			return err
		}
		for _, g := range page.Value {
			into[g.ID] = g.DisplayName
		}
		next = page.NextLink
	}
	return nil
}

func odataEscape(s string) string { return strings.ReplaceAll(s, "'", "''") }

// ---- Preview ----

type PreviewRow struct {
	directory.Candidate
	ShortCode   string `json:"shortCode"` // short code from the UPN ("" = no valid code), helps decide on short-code questions
	Import      bool   `json:"import"`
	Reason      string `json:"reason,omitempty"`
	AdminOptOut bool   `json:"adminOptOut"`
	UserOptOut  bool   `json:"userOptOut"`
	Existing    bool   `json:"existing"`
	// Deleted: the account was deleted by an admin – "soft" (still restorable in Admin → Users) or purged for good
	// (tombstone; Purged = true, readmit via POST …/import/override {oid, readmit: true})
	Deleted bool `json:"deleted,omitempty"`
	Purged  bool `json:"purged,omitempty"`
}

type Preview struct {
	Source   string         `json:"source"`
	Total    int            `json:"total"`
	Import   int            `json:"import"`
	Rows     []PreviewRow   `json:"rows"`
	Facets   map[string]any `json:"facets"` // locations, departments, groups for the rule editor
	Truncate bool           `json:"truncated"`
}

// Candidates returns the directory accounts (Entra or demo) along with their source.
func (s *Syncer) Candidates(ctx context.Context, t store.Tenant, rules directory.Rules) ([]directory.Candidate, map[string]store.DemoUser, string, error) {
	if t.EntraTenantID != nil {
		c, err := s.fetchEntra(ctx, t, rules)
		return c, nil, "entra", err
	}
	demo, err := store.DirectoryUsersAsCandidates(ctx, s.DB.Sys, t.ID)
	if err != nil {
		return nil, nil, "", err
	}
	byOID := map[string]store.DemoUser{}
	out := make([]directory.Candidate, 0, len(demo))
	for _, u := range demo {
		byOID[u.OID] = u
		out = append(out, directory.Candidate{OID: u.OID, Email: u.Email, UPN: u.UPN, DisplayName: u.DisplayName,
			GivenName: u.GivenName, Surname: u.Surname, Department: u.Department, JobTitle: u.JobTitle,
			Location: u.Location, Groups: u.Groups, Enabled: true, Licensed: !strings.HasPrefix(u.OID, "seed-res-"), HireDate: u.HireDate})
	}
	return out, byOID, "demo", nil
}

func (s *Syncer) Preview(ctx context.Context, tenantID uuid.UUID, rules directory.Rules, limit int) (Preview, error) {
	t, err := store.GetTenant(ctx, s.DB.Sys, tenantID)
	if err != nil {
		return Preview{}, err
	}
	// Department rules also match individual parts of multiple departments (tenant's separator)
	rules = rules.WithSeparator(t.Settings.DepartmentSeparator)
	cands, demo, source, err := s.Candidates(ctx, t, rules)
	if err != nil {
		return Preview{}, err
	}
	overrides, err := store.DirectoryOverrides(ctx, s.DB.Sys, tenantID)
	if err != nil {
		return Preview{}, err
	}
	existing := map[string]store.DemoUser{}
	if source == "entra" {
		list, err := store.DirectoryUsersAsCandidates(ctx, s.DB.Sys, tenantID)
		if err != nil {
			return Preview{}, err
		}
		for _, u := range list {
			existing[u.OID] = u
		}
	} else {
		existing = demo
	}
	optOut, softDeleted := map[string]bool{}, map[string]bool{}
	_ = s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT coalesce(entra_oid, id::text), user_opt_out, deleted_at IS NOT NULL FROM users
			WHERE user_opt_out OR deleted_at IS NOT NULL`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var oid string
			var out, del bool
			if rows.Scan(&oid, &out, &del) == nil {
				optOut[oid] = out
				softDeleted[oid] = del
			}
		}
		return nil
	})
	purged, err := store.DeletedDirectoryOIDs(ctx, s.DB.Sys, tenantID)
	if err != nil {
		return Preview{}, err
	}

	p := Preview{Source: source, Total: len(cands), Rows: []PreviewRow{}}
	locs, depts, groups, titles := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for _, c := range cands {
		ok, why := rules.Evaluate(c)
		if ok && purged[c.OID] {
			ok, why = false, "deleted"
		}
		if ok {
			p.Import++
		}
		if c.Location != "" {
			locs[c.Location]++
		}
		if c.Department != "" {
			depts[c.Department]++
		}
		if c.JobTitle != "" {
			titles[c.JobTitle]++
		}
		for _, g := range c.Groups {
			groups[g]++
		}
		_, ex := existing[c.OID]
		p.Rows = append(p.Rows, PreviewRow{Candidate: c, ShortCode: directory.ShortCode(c.UPN), Import: ok, Reason: why, AdminOptOut: overrides[c.OID],
			UserOptOut: optOut[c.OID], Existing: ex, Deleted: softDeleted[c.OID] || purged[c.OID], Purged: purged[c.OID]})
	}
	// Imported first, then alphabetical
	sort.SliceStable(p.Rows, func(i, j int) bool {
		if p.Rows[i].Import != p.Rows[j].Import {
			return p.Rows[i].Import
		}
		return p.Rows[i].DisplayName < p.Rows[j].DisplayName
	})
	if limit > 0 && len(p.Rows) > limit {
		p.Rows, p.Truncate = p.Rows[:limit], true
	}
	p.Facets = map[string]any{"locations": keys(locs), "departments": keys(depts), "groups": keys(groups), "jobTitles": keys(titles)}
	return p, nil
}

func keys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// SearchGroups returns group names for the rule editor's autocomplete (Entra: live prefix search).
func (s *Syncer) SearchGroups(ctx context.Context, t store.Tenant, q string) ([]string, error) {
	q = strings.TrimSpace(q)
	if t.EntraTenantID == nil {
		demo, err := store.DirectoryUsersAsCandidates(ctx, s.DB.Sys, t.ID)
		if err != nil {
			return nil, err
		}
		set := map[string]int{}
		for _, u := range demo {
			for _, g := range u.Groups {
				if q == "" || strings.Contains(strings.ToLower(g), strings.ToLower(q)) {
					set[g]++
				}
			}
		}
		return keys(set), nil
	}
	hc, err := s.client(ctx, t)
	if err != nil {
		return nil, err
	}
	url := graphBase + "/groups?$select=displayName&$top=50&$orderby=displayName&$count=true"
	if q != "" {
		url += "&$filter=" + urlQueryEscape(fmt.Sprintf("startswith(displayName,'%s')", odataEscape(q)))
	}
	var page struct {
		Value []struct {
			DisplayName string `json:"displayName"`
		} `json:"value"`
	}
	if err := getJSON(ctx, hc, url, &page); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(page.Value))
	for _, g := range page.Value {
		out = append(out, g.DisplayName)
	}
	return out, nil
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

// ---- Import / sync ----

// Sync imports according to the rules. Accounts that (no longer) match are disabled, not deleted.
func (s *Syncer) Sync(ctx context.Context, tenantID uuid.UUID) (rep Report, err error) {
	t, err := store.GetTenant(ctx, s.DB.Sys, tenantID)
	if err != nil {
		return rep, err
	}
	if t.Settings.IsManual() { // directory comes via XLSX import; import rules would disable accounts
		return rep, fmt.Errorf("%w: Mandant ohne Entra (manueller Modus)", ErrConfig)
	}
	if !plans.SSOAllowed(t) { // Entra ID SSO/Graph sync is not part of the plan (free/basic)
		return rep, fmt.Errorf("%w: Entra-Sync nicht im Tarif %q enthalten", ErrConfig, t.Plan)
	}
	defer func() {
		status := fmt.Sprintf("ok (%s): %d/%d importiert, %d Fotos, %d deaktiviert", rep.Source, rep.Users, rep.Candidates, rep.Photos, rep.Disabled)
		if rep.SkippedPlan > 0 {
			status += fmt.Sprintf(", %d wegen Tarif-Limit übersprungen", rep.SkippedPlan)
		}
		if rep.SkippedDeleted > 0 {
			status += fmt.Sprintf(", %d gelöschte Personen übersprungen", rep.SkippedDeleted)
		}
		if err != nil {
			status = "error: " + err.Error()
		}
		_ = store.SetSyncStatus(ctx, s.DB.Sys, tenantID, status)
		if err == nil && s.OnDone != nil {
			s.OnDone(tenantID)
		}
	}()
	rules := rulesOf(t)
	cands, demo, source, err := s.Candidates(ctx, t, rules)
	if err != nil {
		return rep, err
	}
	rep.Source, rep.Candidates = source, len(cands)
	overrides, err := store.DirectoryOverrides(ctx, s.DB.Sys, tenantID)
	if err != nil {
		return rep, err
	}
	purged, err := store.DeletedDirectoryOIDs(ctx, s.DB.Sys, tenantID)
	if err != nil {
		return rep, err
	}

	if source == "demo" {
		var off []uuid.UUID
		err = s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
			for _, c := range cands {
				u := demo[c.OID]
				ok, _ := rules.Evaluate(c)
				if store.IsAdminRole(u.Role) {
					ok = true // never lock out admins via rules
				}
				if ok {
					rep.Users++
				} else if u.Enabled {
					rep.Disabled++
					off = append(off, u.ID)
				}
				if err := store.SetEnabled(ctx, tx, u.ID, ok); err != nil {
					return err
				}
				if opt, has := overrides[c.OID]; has {
					if err := store.SetAdminOptOut(ctx, tx, u.ID, opt); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err == nil {
			s.disabled(ctx, off)
		}
		return rep, err
	}

	hc, err := s.client(ctx, t)
	if err != nil {
		return rep, err
	}
	oidToID := map[string]uuid.UUID{}
	var seen []string
	var off []uuid.UUID
	err = s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		depts := map[string]uuid.UUID{}
		var imported []directory.Candidate
		budget, e := plans.NewObjectBudget(ctx, tx, t) // plan: existing people keep updating, new ones need capacity
		if e != nil {
			return e
		}
		defer func() { rep.SkippedPlan = budget.Skipped }()
		for _, c := range cands {
			if ok, _ := rules.Evaluate(c); !ok {
				continue
			}
			if purged[c.OID] { // purged by an admin: never recreated silently (readmit in the import preview)
				rep.SkippedDeleted++
				continue
			}
			if budget.Remaining() >= 0 {
				exists, e := store.DirectoryUserExists(ctx, tx, tenantID, c.OID, c.Email, c.UPN)
				if e != nil {
					return e
				}
				if !exists && !budget.Take() {
					continue
				}
			}
			imported = append(imported, c)
			// Split departments at the tenant's separator (first = primary, rest = additional)
			deptID, extraIDs, e := store.ResolveDepartments(ctx, tx, tenantID,
				directory.SplitDepartments(c.Department, t.Settings.DepartmentSeparator), depts)
			if e != nil {
				return e
			}
			id, e := store.UpsertDirectoryUser(ctx, tx, tenantID, store.DirectoryUser{EntraOID: c.OID, Email: c.Email,
				UPN: c.UPN, DisplayName: c.DisplayName, GivenName: c.GivenName, Surname: c.Surname, DepartmentID: deptID,
				ExtraDeptIDs: extraIDs, JobTitle: c.JobTitle, Location: c.Location, Groups: c.Groups, HireDate: c.HireDate, Enabled: c.Enabled})
			if e != nil {
				return e
			}
			if opt, has := overrides[c.OID]; has {
				if e := store.SetAdminOptOut(ctx, tx, id, opt); e != nil {
					return e
				}
			}
			oidToID[c.OID] = id
			seen = append(seen, c.OID)
		}
		for _, c := range imported {
			var mgr *uuid.UUID
			if m, ok := oidToID[c.ManagerOID]; ok {
				mgr = &m
			}
			if e := store.SetManager(ctx, tx, oidToID[c.OID], mgr); e != nil {
				return e
			}
		}
		off, e = store.DisableMissingUsers(ctx, tx, tenantID, seen)
		rep.Disabled, rep.Departments = len(off), len(depts)
		return e
	})
	if err != nil {
		return rep, err
	}
	s.disabled(ctx, off)
	rep.Users = len(seen)

	var mu sync.Mutex
	sem := make(chan struct{}, 6) // respect Graph throttling
	var wg sync.WaitGroup
	for oid, id := range oidToID {
		wg.Add(1)
		sem <- struct{}{}
		go func(oid string, id uuid.UUID) {
			defer wg.Done()
			defer func() { <-sem }()
			key, old, err := s.syncPhoto(ctx, hc, tenantID, oid, id)
			if err != nil {
				slog.Debug("photo", "oid", oid, "err", err)
				return
			}
			if err := s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.SetPhotoKey(ctx, tx, id, key) }); err == nil &&
				old != "" && (key == nil || *key != old) && strings.HasPrefix(old, tenantID.String()+"/photos/") {
				_ = storage.DeletePhoto(ctx, s.Storage, old) // replaced source photo (with its original/crop)
			}
			if key != nil {
				mu.Lock()
				rep.Photos++
				mu.Unlock()
			}
		}(oid, id)
	}
	wg.Wait()
	return rep, nil
}

// syncPhoto downloads a user's Graph photo and returns the photo key to use plus the previous source key ("" if
// none). An unchanged source image (sha256 = photo_crops.source_hash of the current source key) keeps the current
// key – so an auto or manual crop survives the sync. A new image is stored as original + centred square under a new
// versioned key without crop state; the photo traits job then crops it around the face (game.runAutoCrop).
func (s *Syncer) syncPhoto(ctx context.Context, hc *http.Client, tenantID uuid.UUID, oid string, id uuid.UUID) (*string, string, error) {
	var cur string
	if err := s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT coalesce(imported->>'photoKey', photo_key, '') FROM users WHERE id=$1`, id).Scan(&cur)
	}); err != nil {
		return nil, "", err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, graphBase+"/users/"+oid+"/photo/$value", nil)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, cur, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("photo status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, "", err
	}
	// Generated initials images are not photos → person counts as "without photo" (no photo questions)
	if decoded, _, err := image.Decode(bytes.NewReader(data)); err == nil && storage.IsPlaceholderPhoto(decoded) {
		return nil, cur, nil
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if cur != "" {
		var info store.PhotoCropInfo
		if err := s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
			var e error
			info, e = store.GetPhotoCrop(ctx, tx, cur)
			return e
		}); err != nil {
			return nil, "", err
		}
		if info.SourceHash != nil && *info.SourceHash == hash {
			return &cur, cur, nil // unchanged source photo
		}
	}
	p, err := storage.PreparePhoto(data, nil)
	if err != nil {
		return nil, "", err
	}
	key := storage.VersionedPhotoKey(tenantID, id)
	if err := storage.PutPhoto(ctx, s.Storage, key, p, true); err != nil {
		return nil, "", err
	}
	if err := s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		return store.SetPhotoCrop(ctx, tx, tenantID, key, "", &hash)
	}); err != nil {
		_ = storage.DeletePhoto(ctx, s.Storage, key)
		return nil, "", err
	}
	return &key, cur, nil
}

// ---- SSO wizard: test connection, resolve tenant ID ----

type PermissionCheck struct {
	Permission string `json:"permission"` // application permission in Microsoft Graph
	Purpose    string `json:"purpose"`    // what TeamGuess needs it for (i18n key)
	Required   bool   `json:"required"`
	OK         bool   `json:"ok"`
	Status     int    `json:"status,omitempty"`
	Error      string `json:"error,omitempty"`
}

type ConnectionInfo struct {
	OK                bool              `json:"ok"` // token + all required permissions present
	TokenOK           bool              `json:"tokenOk"`
	Organization      string            `json:"organization,omitempty"`
	VerifiedDomains   []string          `json:"verifiedDomains,omitempty"`
	UnverifiedDomains []string          `json:"unverifiedDomains,omitempty"` // tenant domains unknown to Entra
	Checks            []PermissionCheck `json:"checks"`
	Error             string            `json:"error,omitempty"`
	ErrorCode         string            `json:"errorCode,omitempty"` // e.g. AADSTS7000215
}

// RequiredPermissions: application permissions (Microsoft Graph) the import needs.
var RequiredPermissions = []PermissionCheck{
	{Permission: "User.Read.All", Purpose: "users", Required: true},
	{Permission: "GroupMember.Read.All", Purpose: "groups", Required: false},
	{Permission: "Organization.Read.All", Purpose: "organization", Required: false},
}

var aadstsRe = regexp.MustCompile(`AADSTS\d+`)

// TestConnection fetches a token and checks each required permission individually.
func (s *Syncer) TestConnection(ctx context.Context, t store.Tenant) ConnectionInfo {
	info := ConnectionInfo{Checks: []PermissionCheck{}}
	hc, err := s.client(ctx, t)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	var probe json.RawMessage
	// Token errors (wrong secret, wrong tenant ID, missing consent) show up on the first call.
	firstErr := getJSON(ctx, hc, graphBase+"/users?$top=1&$select=id", &probe)
	if firstErr != nil && !strings.HasPrefix(firstErr.Error(), "graph ") {
		info.Error = firstErr.Error()
		info.ErrorCode = aadstsRe.FindString(firstErr.Error())
		return info
	}
	info.TokenOK = true

	check := func(pc PermissionCheck, err error) PermissionCheck {
		pc.OK = err == nil
		if err != nil {
			pc.Error = err.Error()
			var ge *graphError
			if errors.As(err, &ge) {
				pc.Status, pc.Error = ge.Status, ge.Code+": "+ge.Message
			}
		}
		return pc
	}
	var org struct {
		Value []struct {
			DisplayName     string `json:"displayName"`
			VerifiedDomains []struct {
				Name string `json:"name"`
			} `json:"verifiedDomains"`
		} `json:"value"`
	}
	for _, pc := range RequiredPermissions {
		switch pc.Purpose {
		case "users":
			info.Checks = append(info.Checks, check(pc, firstErr))
		case "groups":
			info.Checks = append(info.Checks, check(pc, getJSON(ctx, hc, graphBase+"/groups?$top=1&$select=id", &probe)))
		case "organization":
			info.Checks = append(info.Checks, check(pc, getJSON(ctx, hc, graphBase+"/organization?$select=displayName,verifiedDomains", &org)))
		}
	}
	verified := map[string]bool{}
	if len(org.Value) > 0 {
		info.Organization = org.Value[0].DisplayName
		for _, d := range org.Value[0].VerifiedDomains {
			name := strings.ToLower(d.Name)
			verified[name] = true
			if !strings.HasSuffix(name, ".onmicrosoft.com") || len(org.Value[0].VerifiedDomains) == 1 {
				info.VerifiedDomains = append(info.VerifiedDomains, name)
			}
		}
		for _, d := range t.EmailDomains {
			if !verified[strings.ToLower(d)] {
				info.UnverifiedDomains = append(info.UnverifiedDomains, d)
			}
		}
	}
	info.OK = true
	for _, c := range info.Checks {
		if c.Required && !c.OK {
			info.OK = false
		}
	}
	return info
}

// ResolveTenantID determines the Entra tenant ID for a domain (public OpenID configuration).
func ResolveTenantID(ctx context.Context, domain string) (string, error) {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if domain == "" || strings.ContainsAny(domain, "/?#@ ") {
		return "", errors.New("ungültige Domain")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://login.microsoftonline.com/"+domain+"/v2.0/.well-known/openid-configuration", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Domain %s ist keinem Entra-Tenant zugeordnet", domain)
	}
	var cfg struct {
		Issuer string `json:"issuer"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		return "", err
	}
	// issuer: https://login.microsoftonline.com/<tid>/v2.0
	parts := strings.Split(strings.TrimPrefix(cfg.Issuer, "https://"), "/")
	if len(parts) < 2 {
		return "", errors.New("unerwartete OpenID-Konfiguration")
	}
	if _, err := uuid.Parse(parts[1]); err != nil {
		return "", errors.New("keine Tenant-ID gefunden")
	}
	return parts[1], nil
}

type graphError struct {
	Status  int
	Code    string
	Message string
}

func (e *graphError) Error() string {
	return fmt.Sprintf("graph %d: %s: %s", e.Status, e.Code, e.Message)
}

func getJSON(ctx context.Context, hc *http.Client, url string, v any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("ConsistencyLevel", "eventual")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4000))
		ge := &graphError{Status: resp.StatusCode, Message: string(body)}
		var parsed struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &parsed) == nil && parsed.Error.Code != "" {
			ge.Code, ge.Message = parsed.Error.Code, parsed.Error.Message
		}
		return ge
	}
	return json.NewDecoder(resp.Body).Decode(v)
}
