package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
)

// Entra wraps the OIDC authorization code flow with PKCE against Microsoft Entra ID.
// Per tenant, either its own app registration or the central (multi-tenant) app is used.
type Entra struct {
	ClientID     string // central app (optional)
	ClientSecret string
	RedirectURL  string
	rdb          *redis.Client
}

// Creds are the app credentials a tenant signs in with.
type Creds struct {
	ClientID string
	Secret   string
}

func NewEntra(clientID, secret, redirect string, rdb *redis.Client) *Entra {
	return &Entra{ClientID: clientID, ClientSecret: secret, RedirectURL: redirect, rdb: rdb}
}

func (e *Entra) Enabled() bool { return e.ClientID != "" && e.ClientSecret != "" }

// Global returns the central app (if configured).
func (e *Entra) Global() (Creds, bool) { return Creds{e.ClientID, e.ClientSecret}, e.Enabled() }

type loginState struct {
	TenantSlug string `json:"tenant"`
	ClientID   string `json:"clientId"`
	EntraTID   string `json:"tid"`
	Nonce      string `json:"nonce"`
	Verifier   string `json:"verifier"`
	Redirect   string `json:"redirect,omitempty"` // redirect URI of the host that started the login (subdomain mode)
}

func (e *Entra) config(tid string, c Creds, redirect string) oauth2.Config {
	base := "https://login.microsoftonline.com/" + tid + "/oauth2/v2.0"
	if redirect == "" {
		redirect = e.RedirectURL
	}
	return oauth2.Config{ClientID: c.ClientID, ClientSecret: c.Secret, RedirectURL: redirect,
		Endpoint: oauth2.Endpoint{AuthURL: base + "/authorize", TokenURL: base + "/token"},
		Scopes:   []string{oidc.ScopeOpenID, "profile", "email"}}
}

// AuthURL builds the redirect URL to Microsoft and stores state/nonce/PKCE in Redis.
// redirect is the callback URL of the requesting host ("" = the default RedirectURL); the token exchange
// uses the same value.
func (e *Entra) AuthURL(ctx context.Context, tenantSlug, entraTID string, c Creds, loginHint, redirect string) (string, error) {
	st := loginState{TenantSlug: tenantSlug, ClientID: c.ClientID, EntraTID: entraTID, Nonce: RandomToken(16),
		Verifier: oauth2.GenerateVerifier(), Redirect: redirect}
	state := RandomToken(24)
	b, _ := json.Marshal(st)
	if err := e.rdb.Set(ctx, "oidc:"+state, b, 10*time.Minute).Err(); err != nil {
		return "", err
	}
	cfg := e.config(entraTID, c, redirect)
	opts := []oauth2.AuthCodeOption{oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier)}
	if loginHint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", loginHint))
	}
	return cfg.AuthCodeURL(state, opts...), nil
}

type Claims struct {
	OID               string `json:"oid"`
	TID               string `json:"tid"`
	Name              string `json:"name"`
	Email             string `json:"email"`
	PreferredUsername string `json:"preferred_username"`
	Nonce             string `json:"nonce"`
	// XmsEdov: optional claim "Email Domain Owner Verified" – only with it is "email" trustworthy
	// (otherwise the claim may contain an arbitrary address entered in a foreign tenant).
	XmsEdov FlexBool `json:"xms_edov"`
}

// FlexBool accepts true/false as well as "1"/"true" (Entra sometimes sends optional claims as strings).
type FlexBool bool

func (b *FlexBool) UnmarshalJSON(raw []byte) error {
	switch strings.Trim(strings.ToLower(string(raw)), `"`) {
	case "true", "1":
		*b = true
	default:
		*b = false
	}
	return nil
}

// Exchange exchanges the code, verifies the ID token and returns claims + tenant slug.
// creds returns the app credentials for the tenant slug (the secret is not stored in the state).
func (e *Entra) Exchange(ctx context.Context, state, code string, creds func(slug string) (Creds, error)) (Claims, string, error) {
	raw, err := e.rdb.GetDel(ctx, "oidc:"+state).Bytes()
	if err != nil {
		return Claims{}, "", errors.New("Login-Status abgelaufen, bitte erneut anmelden")
	}
	var st loginState
	if err := json.Unmarshal(raw, &st); err != nil {
		return Claims{}, "", err
	}
	app, err := creds(st.TenantSlug)
	if err != nil {
		return Claims{}, "", err
	}
	if app.ClientID != st.ClientID {
		return Claims{}, "", errors.New("App-Konfiguration hat sich während der Anmeldung geändert")
	}
	cfg := e.config(st.EntraTID, app, st.Redirect)
	tok, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return Claims{}, "", fmt.Errorf("token exchange: %w", err)
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok {
		return Claims{}, "", errors.New("kein id_token erhalten")
	}
	provider, err := oidc.NewProvider(ctx, "https://login.microsoftonline.com/"+st.EntraTID+"/v2.0")
	if err != nil {
		return Claims{}, "", fmt.Errorf("oidc discovery: %w", err)
	}
	idt, err := provider.Verifier(&oidc.Config{ClientID: app.ClientID}).Verify(ctx, rawID)
	if err != nil {
		return Claims{}, "", fmt.Errorf("id_token ungültig: %w", err)
	}
	var c Claims
	if err := idt.Claims(&c); err != nil {
		return Claims{}, "", err
	}
	if c.Nonce != st.Nonce {
		return Claims{}, "", errors.New("nonce stimmt nicht")
	}
	if c.TID != st.EntraTID {
		return Claims{}, "", errors.New("Anmeldung aus falschem Entra-Tenant")
	}
	if c.OID == "" {
		return Claims{}, "", errors.New("id_token ohne oid")
	}
	return c, st.TenantSlug, nil
}
