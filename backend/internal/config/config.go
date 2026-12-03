// Package config loads the runtime configuration from environment variables.
package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	HTTPAddr  string
	PublicURL string // frontend origin, e.g. http://localhost:1337
	// BaseDomain enables subdomain mode (e.g. "teamguess.app"): <base> = landing page, admin.<base> = admin login,
	// <slug>.<base> = tenant. Empty = single mode (one host, /login/<slug>).
	BaseDomain string
	// SingleTenant (env TENANT, single mode only): slug of the instance's tenant – /login goes straight to its sign-in.
	SingleTenant string
	DatabaseURL  string // owner role: migrations, system jobs, super admin
	DatabaseApp  string // app role with row-level security
	RedisURL     string
	StorageDir   string // photos/images (Kubernetes: PersistentVolume)
	// FaceModelDir (env FACE_MODEL_DIR): local age/gender model + ONNX Runtime library (package face);
	// default = the vendored files relative to backend/, image: /opt/face
	FaceModelDir  string
	EntraClientID string
	EntraSecret   string
	DevAuth       bool
	EncryptionKey string // base64, 32 bytes; encrypts API keys/secrets in the DB
	SuperAdmins   []string
	Role          string // all | api | worker
	SeedOnStart   bool
	// Load test on prod (temporary): tenant "loadtest" with LoadtestUsers people, login only with token
	LoadtestToken string
	// DemoTenants (env DEMO_TENANTS, e.g. "demo:company,familydemo:family"): demo tenants ensured on start
	DemoTenants   string
	LoadtestUsers int
	SMTP          SMTP
	// Imprint (env IMPRINT, lines separated by "|", e.g. "Jane Doe|Main Street 1|12345 City") and ImprintEmail
	// (env IMPRINT_EMAIL): legal notice of this installation on the product website (/privacy-impress.html).
	// Empty = no imprint block; the privacy notices then name a neutral operator.
	Imprint      []string
	ImprintEmail string
	// TenantImportMaxMB (env TENANT_IMPORT_MAX_MB): max. upload size of a tenant import ZIP (super admin)
	TenantImportMaxMB int
	// LogPersist (env LOG_PERSIST, default true): server logs >= info are also written to system_logs (log viewer)
	LogPersist bool
	// LogRetentionDays (env LOG_RETENTION_DAYS, default 30): retention of non-critical system_logs rows
	LogRetentionDays int
	// AuditRetentionDays (env AUDIT_RETENTION_DAYS, default 365): retention of critical audit events
	AuditRetentionDays int
}

// SMTP: sending login codes and password resets. Without a host nothing is sent (DEV_AUTH: log).
type SMTP struct {
	Host     string
	Port     int
	User     string
	Password string
	From     string // e.g. "TeamGuess <noreply@example.com>"
	TLS      string // starttls (default) | tls (implicit, port 465) | none (local only, e.g. Mailpit)
}

func Load() Config {
	return Config{
		HTTPAddr:      env("HTTP_ADDR", ":8080"),
		PublicURL:     strings.TrimRight(env("PUBLIC_URL", "http://localhost:1337"), "/"),
		BaseDomain:    strings.ToLower(strings.Trim(strings.TrimSpace(env("BASE_DOMAIN", "")), ".")),
		SingleTenant:  strings.ToLower(strings.TrimSpace(env("TENANT", ""))),
		DatabaseURL:   env("DATABASE_URL", "postgres://teamguess:teamguess@localhost:55432/teamguess?sslmode=disable"),
		DatabaseApp:   env("DATABASE_APP_URL", "postgres://teamguess_app:teamguess_app@localhost:55432/teamguess?sslmode=disable"),
		RedisURL:      env("REDIS_URL", "redis://localhost:56380/0"),
		StorageDir:    env("STORAGE_DIR", "./data/media"),
		FaceModelDir:  env("FACE_MODEL_DIR", "./third_party/agegender"),
		EntraClientID: env("ENTRA_CLIENT_ID", ""),
		EntraSecret:   env("ENTRA_CLIENT_SECRET", ""),
		DevAuth:       envBool("DEV_AUTH", false),
		EncryptionKey: env("ENCRYPTION_KEY", ""),
		SuperAdmins:   splitList(env("SUPER_ADMIN_EMAILS", "")),
		Role:          env("ROLE", "all"),
		SeedOnStart:   envBool("SEED_ON_START", false),
		LoadtestToken: env("LOADTEST_TOKEN", ""),
		DemoTenants:   env("DEMO_TENANTS", ""),
		LoadtestUsers: envInt("LOADTEST_USERS", 500),
		SMTP: SMTP{Host: env("SMTP_HOST", ""), Port: envInt("SMTP_PORT", 587), User: env("SMTP_USER", ""),
			Password: env("SMTP_PASSWORD", ""), From: env("SMTP_FROM", ""), TLS: strings.ToLower(env("SMTP_TLS", "starttls"))},
		Imprint:            splitImprint(env("IMPRINT", "")),
		ImprintEmail:       strings.TrimSpace(env("IMPRINT_EMAIL", "")),
		TenantImportMaxMB:  envInt("TENANT_IMPORT_MAX_MB", 1024),
		LogPersist:         envBool("LOG_PERSIST", true),
		LogRetentionDays:   envInt("LOG_RETENTION_DAYS", 30),
		AuditRetentionDays: envInt("AUDIT_RETENTION_DAYS", 365),
	}
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v, err := strconv.ParseBool(env(key, strconv.FormatBool(def)))
	if err != nil {
		return def
	}
	return v
}

func envInt(key string, def int) int {
	v, err := strconv.Atoi(env(key, strconv.Itoa(def)))
	if err != nil {
		return def
	}
	return v
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// splitImprint splits the IMPRINT value at "|" into trimmed, non-empty lines.
func splitImprint(v string) []string {
	var out []string
	for _, l := range strings.Split(v, "|") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
