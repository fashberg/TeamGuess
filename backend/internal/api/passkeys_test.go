package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/store"
)

// softAuthenticator: a minimal software passkey (ES256, attestation "none", UP+UV) for API tests.
type softAuthenticator struct {
	key        *ecdsa.PrivateKey
	credID     []byte
	userHandle []byte
	count      uint32
}

var b64u = base64.RawURLEncoding

func newSoftAuthenticator(t *testing.T) *softAuthenticator {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &softAuthenticator{key: k, credID: id}
}

func pkOptions(t *testing.T, r mtResp) map[string]any {
	t.Helper()
	pk, ok := r.body["publicKey"].(map[string]any)
	if r.code != 200 || !ok {
		t.Fatalf("options: %d %v", r.code, r.body)
	}
	return pk
}

func clientData(typ, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

// register answers PublicKeyCredentialCreationOptions with a RegistrationResponseJSON.
func (a *softAuthenticator) register(t *testing.T, opts map[string]any, origin string) map[string]any {
	t.Helper()
	rp := opts["rp"].(map[string]any)["id"].(string)
	uh, err := b64u.DecodeString(opts["user"].(map[string]any)["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	a.userHandle = uh
	x, y := make([]byte, 32), make([]byte, 32)
	a.key.PublicKey.X.FillBytes(x)
	a.key.PublicKey.Y.FillBytes(y)
	cose, err := webauthncbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	if err != nil {
		t.Fatal(err)
	}
	rpHash := sha256.Sum256([]byte(rp))
	auth := append([]byte{}, rpHash[:]...)
	auth = append(auth, 0x45, 0, 0, 0, 0) // UP | UV | AT, counter 0
	auth = append(auth, make([]byte, 16)...)
	auth = binary.BigEndian.AppendUint16(auth, uint16(len(a.credID)))
	auth = append(auth, a.credID...)
	auth = append(auth, cose...)
	att, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"id": b64u.EncodeToString(a.credID), "rawId": b64u.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64u.EncodeToString(clientData("webauthn.create", opts["challenge"].(string), origin)),
			"attestationObject": b64u.EncodeToString(att), "transports": []string{"internal"}},
		"clientExtensionResults": map[string]any{}, "authenticatorAttachment": "platform"}
}

// assert answers PublicKeyCredentialRequestOptions with an AuthenticationResponseJSON.
func (a *softAuthenticator) assert(t *testing.T, opts map[string]any, origin string) map[string]any {
	t.Helper()
	a.count++
	rpHash := sha256.Sum256([]byte(opts["rpId"].(string)))
	auth := append([]byte{}, rpHash[:]...)
	auth = append(auth, 0x05) // UP | UV
	auth = binary.BigEndian.AppendUint32(auth, a.count)
	cd := clientData("webauthn.get", opts["challenge"].(string), origin)
	cdHash := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, auth...), cdHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"id": b64u.EncodeToString(a.credID), "rawId": b64u.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64u.EncodeToString(cd), "authenticatorData": b64u.EncodeToString(auth),
			"signature": b64u.EncodeToString(sig), "userHandle": b64u.EncodeToString(a.userHandle)},
		"clientExtensionResults": map[string]any{}}
}

// passkeyLogin runs start + finish on a host.
func (e *manualEnv) passkeyLogin(a *softAuthenticator, host string) mtResp {
	e.t.Helper()
	st := e.hdo("POST", "/api/auth/passkey/start", host, nil)
	opts := pkOptions(e.t, st)
	return e.hdo("POST", "/api/auth/passkey/finish?id="+st.body["id"].(string), host, a.assert(e.t, opts, "https://"+host))
}

func (e *manualEnv) registerPasskey(a *softAuthenticator, host, name string, sess *http.Cookie) mtResp {
	e.t.Helper()
	opts := pkOptions(e.t, e.hdo("POST", "/api/me/passkeys/register/start", host, nil, sess))
	return e.hdo("POST", "/api/me/passkeys/register/finish?name="+name, host, a.register(e.t, opts, "https://"+host), sess)
}

func TestPasskeyFlow(t *testing.T) {
	e := newSubEnv(t)
	tn, other := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	host, otherHost, adminHost := tn.Slug+"."+testBase, other.Slug+"."+testBase, "admin."+testBase
	email := "pk." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RolePlayer)
	sess := e.session(tn, uid, store.RolePlayer, email)

	// registration options: RP = base domain, discoverable + user verification required
	opts := pkOptions(t, e.hdo("POST", "/api/me/passkeys/register/start", host, nil, sess))
	sel := opts["authenticatorSelection"].(map[string]any)
	if opts["rp"].(map[string]any)["id"] != testBase || sel["residentKey"] != "required" || sel["userVerification"] != "required" {
		t.Fatalf("registration options: %v", opts)
	}
	a := newSoftAuthenticator(t)
	// wrong origin is rejected (and the challenge is used up)
	if r := e.hdo("POST", "/api/me/passkeys/register/finish", host, a.register(t, opts, "https://evil.test"), sess); r.code != 400 {
		t.Fatalf("foreign origin: %d %v", r.code, r.body)
	}
	r := e.registerPasskey(a, host, "Laptop", sess)
	pkv, _ := r.body["passkey"].(map[string]any)
	if r.code != 200 || pkv["name"] != "Laptop" {
		t.Fatalf("register: %d %v", r.code, r.body)
	}
	if r := e.registerPasskey(a, host, "again", sess); r.code != 409 {
		t.Errorf("same credential twice: %d %v", r.code, r.body)
	}
	if l := e.hdo("GET", "/api/me/passkeys", host, nil, sess); len(l.body["passkeys"].([]any)) != 1 {
		t.Fatalf("list: %v", l.body)
	}
	if c := e.hdo("GET", "/api/auth/config", host, nil); c.body["passkeys"] != true {
		t.Errorf("auth config: %v", c.body)
	}

	// login on the own tenant host
	r = e.passkeyLogin(a, host)
	if r.code != 200 || r.body["ok"] != true {
		t.Fatalf("passkey login: %d %v", r.code, r.body)
	}
	if me := e.hdo("GET", "/api/me", host, nil, mtSession(t, r)); me.body["user"].(map[string]any)["id"] != uid.String() {
		t.Fatalf("me after passkey login: %v", me.body["user"])
	}
	l := e.hdo("GET", "/api/me/passkeys", host, nil, sess)
	if l.body["passkeys"].([]any)[0].(map[string]any)["lastUsedAt"] == nil {
		t.Error("lastUsedAt not set")
	}
	// host enforcement: another tenant's host / admin host for a player
	if r := e.passkeyLogin(a, otherHost); r.code != 403 || r.body["error"] != "wrong_host" {
		t.Errorf("foreign tenant host: %d %v", r.code, r.body)
	}
	if r := e.passkeyLogin(a, adminHost); r.code != 403 || r.body["error"] != "admin_only" {
		t.Errorf("admin host, player: %d %v", r.code, r.body)
	}
	if r := e.hdo("POST", "/api/auth/passkey/start", testBase, nil); r.code != 403 {
		t.Errorf("landing host: %d", r.code)
	}
	// replay of a used challenge
	st := e.hdo("POST", "/api/auth/passkey/start", host, nil)
	resp := a.assert(t, pkOptions(t, st), "https://"+host)
	e.hdo("POST", "/api/auth/passkey/finish?id="+st.body["id"].(string), host, resp)
	if r := e.hdo("POST", "/api/auth/passkey/finish?id="+st.body["id"].(string), host, resp); r.code != 401 || r.body["error"] != "passkey_invalid" {
		t.Errorf("replay: %d %v", r.code, r.body)
	}
	// a disabled account can't sign in
	e.exec(`UPDATE users SET account_enabled=false WHERE id=$1`, uid)
	e.s.activeCache = nil
	if r := e.passkeyLogin(a, host); r.code != 403 || r.body["error"] != "account_disabled" {
		t.Errorf("disabled account: %d %v", r.code, r.body)
	}
	e.exec(`UPDATE users SET account_enabled=true WHERE id=$1`, uid)

	// rename / delete
	id := pkv["id"].(string)
	if r := e.hdo("PUT", "/api/me/passkeys/"+id, host, map[string]string{"name": "  Phone  "}, sess); r.code != 204 {
		t.Errorf("rename: %d %v", r.code, r.body)
	}
	if l := e.hdo("GET", "/api/me/passkeys", host, nil, sess); l.body["passkeys"].([]any)[0].(map[string]any)["name"] != "Phone" {
		t.Errorf("renamed: %v", l.body)
	}
	otherSess := e.session(tn, e.user(tn, "o."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer), store.RolePlayer, "")
	if r := e.hdo("DELETE", "/api/me/passkeys/"+id, host, nil, otherSess); r.code != 404 {
		t.Errorf("delete someone else's passkey: %d", r.code)
	}
	if r := e.hdo("DELETE", "/api/me/passkeys/"+id, host, nil, sess); r.code != 204 {
		t.Errorf("delete: %d %v", r.code, r.body)
	}
	if r := e.passkeyLogin(a, host); r.code != 401 || r.body["error"] != "passkey_invalid" {
		t.Errorf("deleted passkey: %d %v", r.code, r.body)
	}
}

// Admins sign in on the admin host with a passkey – no TOTP step (user verification = second factor); passkeys
// are only for accounts that can sign in locally.
func TestPasskeyAdminHostAndAvailability(t *testing.T) {
	e := newSubEnv(t)
	tn := e.tenant(store.TenantActive, false)
	host, adminHost := tn.Slug+"."+testBase, "admin."+testBase
	email := "pka." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RoleTenantAdmin)
	hash, _ := bcrypt.GenerateFromPassword([]byte("richtig-richtig"), bcrypt.MinCost)
	if err := store.SetPassword(context.Background(), e.s.DB.Sys, uid, string(hash), ""); err != nil {
		t.Fatal(err)
	}
	sess := e.session(tn, uid, store.RoleTenantAdmin, email)
	a := newSoftAuthenticator(t)
	if r := e.registerPasskey(a, host, "Key", sess); r.code != 200 {
		t.Fatalf("register on tenant host: %d %v", r.code, r.body)
	}
	// a tenant admin's passkey doesn't open the platform console
	if r := e.passkeyLogin(a, adminHost); r.code != 403 || r.body["error"] != "admin_only" {
		t.Fatalf("tenant admin passkey on admin host: %d %v", r.code, r.body)
	}
	if err := store.SetUserRole(context.Background(), e.s.DB.Sys, uid, store.RoleSuperAdmin); err != nil {
		t.Fatal(err)
	}
	r := e.passkeyLogin(a, adminHost)
	if r.code != 200 || r.body["ok"] != true {
		t.Fatalf("admin passkey login: %d %v", r.code, r.body)
	}
	if me := e.hdo("GET", "/api/me", adminHost, nil, mtSession(t, r)); me.code != 200 {
		t.Errorf("admin host session: %d", me.code)
	}
	// the same passkey also works on the tenant host (RP ID = base domain)
	if r := e.passkeyLogin(a, host); r.code != 200 {
		t.Errorf("tenant host: %d %v", r.code, r.body)
	}
	// a login reset removes passkeys together with password + TOTP
	if err := store.DeleteCredential(context.Background(), e.s.DB.Sys, uid); err != nil {
		t.Fatal(err)
	}
	if r := e.passkeyLogin(a, host); r.code != 401 {
		t.Errorf("after login reset: %d %v", r.code, r.body)
	}

	// Entra tenant: accounts without a local password keep using SSO
	et, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: "Entra pk", Slug: "pk-" + uuid.NewString()[:8],
		Status: store.TenantActive}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.exec(`DELETE FROM tenants WHERE id=$1`, et.ID) })
	pl := e.user(et, "sso."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	es := e.session(et, pl, store.RolePlayer, "")
	if r := e.hdo("POST", "/api/me/passkeys/register/start", et.Slug+"."+testBase, nil, es); r.code != 403 || r.body["error"] != errSSOManaged {
		t.Errorf("entra account: %d %v", r.code, r.body)
	}
	if r := e.hdo("GET", "/api/me/security", et.Slug+"."+testBase, nil, es); r.body["passkeys"] != false {
		t.Errorf("security passkeys flag: %v", r.body)
	}
}

// Elevation applies to passkey logins as well (proven address in SUPER_ADMIN_EMAILS).
func TestPasskeyElevation(t *testing.T) {
	e := newSubEnv(t)
	tn := e.tenant(store.TenantActive, false)
	host := tn.Slug + "." + testBase
	email := "pke." + uuid.NewString()[:6] + "@corp.test"
	e.s.Cfg.SuperAdmins = []string{email}
	uid := e.user(tn, email, store.RolePlayer)
	sess := e.session(tn, uid, store.RolePlayer, email)
	a := newSoftAuthenticator(t)
	if r := e.registerPasskey(a, host, "k", sess); r.code != 200 {
		t.Fatalf("register: %d %v", r.code, r.body)
	}
	if r := e.passkeyLogin(a, adminHost(t)); r.code != 403 || r.body["error"] != "admin_only" {
		t.Errorf("unproven address on admin host: %d %v", r.code, r.body)
	}
	if err := store.MarkEmailVerified(context.Background(), e.s.DB.Sys, uid, email); err != nil {
		t.Fatal(err)
	}
	r := e.passkeyLogin(a, host)
	if me := e.hdo("GET", "/api/me", host, nil, mtSession(t, r)); meRole(me) != store.RoleSuperAdmin {
		t.Errorf("passkey login not elevated: %v", me.body["user"])
	}
	if r := e.passkeyLogin(a, adminHost(t)); r.code != 200 {
		t.Errorf("elevated on admin host: %d %v", r.code, r.body)
	}
}

func adminHost(*testing.T) string { return "admin." + testBase }
