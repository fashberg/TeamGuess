// Package bootstrap creates the first tenant and platform admin on an empty installation.
package bootstrap

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/store"
)

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// CreateAdmin creates the tenant (if needed) and a platform admin with a random password.
// TOTP is set up on first login. A later SSO login is merged via email/UPN.
func CreateAdmin(ctx context.Context, d *db.DB, email, tenantName string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(email, "@") {
		return errors.New("ungültige E-Mail")
	}
	slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(tenantName), "-"), "-")
	if len(slug) < 2 || slug == "local" || slug == "admin" || slug == "api" || slug == "login" {
		slug = "org-" + slug // reserved paths (e.g. /login/local)
	}
	t, err := store.GetTenantBySlug(ctx, d.Sys, slug)
	if errors.Is(err, store.ErrNotFound) {
		domain := email[strings.Index(email, "@")+1:]
		t, err = store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: tenantName, Slug: slug, EmailDomains: []string{domain}}, nil)
	}
	if err != nil {
		return err
	}
	var userID string
	err = d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUserByEmail(ctx, tx, t.ID, email)
		if errors.Is(err, store.ErrNotFound) {
			id, err := store.CreateUser(ctx, tx, t.ID, nil, email, strings.Split(email, "@")[0], "super_admin")
			userID = id.String()
			return err
		}
		if err != nil {
			return err
		}
		userID = u.ID.String()
		return store.SetUserRole(ctx, tx, u.ID, "super_admin")
	})
	if err != nil {
		return err
	}
	raw := make([]byte, 15)
	_, _ = rand.Read(raw)
	password := base64.RawURLEncoding.EncodeToString(raw)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return err
	}
	if _, err := d.Sys.Exec(ctx, `INSERT INTO local_credentials (user_id, password_hash) VALUES ($1,$2)
		ON CONFLICT (user_id) DO UPDATE SET password_hash=$2, totp_secret_enc=NULL, totp_enabled=false, failed_attempts=0, locked_until=NULL`,
		userID, string(hash)); err != nil {
		return err
	}
	fmt.Printf("\nPlattform-Admin angelegt\n  Mandant:  %s (%s)\n  Login:    %s\n  Passwort: %s\n  → Admin-Login öffnen und TOTP einrichten.\n\n", t.Name, t.Slug, email, password)
	return nil
}
