package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

func chatPeopleIDs(t *testing.T, e *manualEnv, c *http.Cookie, q string) map[string]bool {
	t.Helper()
	req := e.rawReq("GET", "/api/chat/people?q="+q, "", "", nil, c)
	if req.Code != 200 {
		t.Fatalf("people: %d %s", req.Code, req.Body.String())
	}
	out := map[string]bool{}
	for _, part := range strings.Split(req.Body.String(), `"userId":"`)[1:] {
		out[part[:36]] = true
	}
	return out
}

// TestChatCompany: company tenants open 1:1 chats only between duel opponents; one conversation per pair; members
// only; paging; unread/read; encryption at rest; photos member-only; deleting an account removes the conversation.
func TestChatCompany(t *testing.T) {
	de := newDuelEnv(t)
	e := de.manualEnv
	ctx := context.Background()
	a, b, c := de.ids[0], de.ids[1], de.ids[2]
	ca, cb, cc := de.cookies[a], de.cookies[b], de.cookies[c]

	if r := e.do("POST", "/api/chat/direct", map[string]any{"userId": b}, ca); r.code != 403 || r.body["error"] != "chat_not_available" {
		t.Fatalf("company chat without a duel: %d %v", r.code, r.body)
	}
	if ids := chatPeopleIDs(t, e, ca, ""); len(ids) != 0 {
		t.Errorf("people without duels: %v", ids)
	}
	de.exec(`INSERT INTO duel_results (tenant_id, duel_id, player_a, player_b, winner, finished_at) VALUES ($1, $2, $3, $4, $3, now())`,
		de.tn.ID, uuid.New(), b, a)
	if ids := chatPeopleIDs(t, e, ca, "be"); len(ids) != 1 || !ids[b.String()] {
		t.Errorf("people after the duel: %v", ids)
	}
	if ids := chatPeopleIDs(t, e, ca, "zzz"); len(ids) != 0 {
		t.Errorf("people search filter: %v", ids)
	}
	r := e.do("POST", "/api/chat/direct", map[string]any{"userId": b}, ca)
	if r.code != 200 || r.body["kind"] != "direct" || r.body["unread"] != float64(0) || r.body["last"] != nil {
		t.Fatalf("direct: %d %v", r.code, r.body)
	}
	conv := r.body["id"].(string)
	if ms := r.body["members"].([]any); len(ms) != 1 || ms[0].(map[string]any)["userId"] != b.String() || ms[0].(map[string]any)["name"] != "Ben Brandt" {
		t.Errorf("members (without the caller): %v", ms)
	}
	if r := e.do("POST", "/api/chat/direct", map[string]any{"userId": a}, cb); r.code != 200 || r.body["id"] != conv {
		t.Errorf("same pair from the other side: %d %v", r.code, r.body)
	}
	if n := de.count(`SELECT count(*) FROM chat_conversations WHERE tenant_id=$1`, de.tn.ID); n != 1 {
		t.Errorf("conversations: %d", n)
	}
	if r := e.do("POST", "/api/chat/direct", map[string]any{"userId": a}, ca); r.code != 403 {
		t.Errorf("chat with oneself: %d", r.code)
	}
	if r := e.do("GET", "/api/chat", nil, ca); r.code != 200 || len(r.body["conversations"].([]any)) != 0 {
		t.Errorf("empty conversations stay out of the list: %d %v", r.code, r.body)
	}

	// sending: validation, members only
	base := "/api/chat/" + conv
	// a single conversation, also without messages; non-members get 404
	if r := e.do("GET", base, nil, ca); r.code != 200 || r.body["id"] != conv || r.body["last"] != nil {
		t.Fatalf("conversation: %d %v", r.code, r.body)
	}
	if r := e.do("GET", base, nil, cc); r.code != 404 {
		t.Fatalf("conversation for a non-member: %d", r.code)
	}
	if r := e.do("POST", base+"/messages", map[string]any{"text": "   "}, ca); r.code != 400 || r.body["error"] != "empty_message" {
		t.Errorf("empty: %d %v", r.code, r.body)
	}
	if r := e.do("POST", base+"/messages", map[string]any{"text": strings.Repeat("ä", 4001)}, ca); r.code != 400 || r.body["error"] != "text_too_long" {
		t.Errorf("too long: %d %v", r.code, r.body)
	}
	secretText := "Geheimes Treffen um 12 🙂 " + uuid.NewString()
	r = e.do("POST", base+"/messages", map[string]any{"text": "  " + secretText + "\n"}, ca)
	if r.code != 200 || r.body["text"] != secretText || r.body["senderId"] != a.String() || r.body["image"] != nil || r.body["at"] == nil {
		t.Fatalf("send: %d %v", r.code, r.body)
	}
	firstID := r.body["id"].(string)
	for _, x := range []struct{ m, p string }{{"GET", base + "/messages"}, {"POST", base + "/messages"}, {"POST", base + "/read"}} {
		if r := e.do(x.m, x.p, map[string]any{"text": "hi"}, cc); r.code != 404 {
			t.Errorf("non-member %s %s: %d %v", x.m, x.p, r.code, r.body)
		}
	}
	if r := e.do("GET", "/api/chat/"+uuid.NewString()+"/messages", nil, ca); r.code != 404 {
		t.Errorf("unknown conversation: %d", r.code)
	}

	// encryption at rest
	var enc []byte
	var ver int
	if err := e.s.DB.Sys.QueryRow(ctx, `SELECT body_enc, enc_version FROM chat_messages WHERE id=$1`, firstID).Scan(&enc, &ver); err != nil {
		t.Fatal(err)
	}
	if ver != 1 || len(enc) == 0 || bytes.Contains(enc, []byte("Geheimes")) || bytes.Contains(enc, []byte(secretText[len(secretText)-36:])) {
		t.Errorf("body not encrypted at rest (version %d): %q", ver, enc)
	}

	// unread + read
	r = e.do("GET", "/api/chat", nil, cb)
	convs := r.body["conversations"].([]any)
	if r.code != 200 || len(convs) != 1 || r.body["unreadTotal"] != float64(1) {
		t.Fatalf("list of B: %d %v", r.code, r.body)
	}
	cv := convs[0].(map[string]any)
	last := cv["last"].(map[string]any)
	if cv["id"] != conv || cv["unread"] != float64(1) || last["id"] != firstID || last["image"] != false ||
		!strings.HasPrefix(secretText, strings.TrimSuffix(last["text"].(string), "…")) || len([]rune(last["text"].(string))) > 80 {
		t.Errorf("conversation of B: %v", cv)
	}
	if r := e.do("GET", "/api/chat", nil, ca); r.body["unreadTotal"] != float64(0) {
		t.Errorf("own messages are read: %v", r.body)
	}
	if r := e.do("POST", base+"/read", nil, cb); r.code != 200 || r.body["unreadTotal"] != float64(0) {
		t.Errorf("read: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/chat", nil, cb); r.body["unreadTotal"] != float64(0) {
		t.Errorf("after read: %v", r.body)
	}
	if r := e.do("GET", "/api/me", nil, cb); r.body["chatUnread"] != nil {
		t.Errorf("company /me without chatUnread: %v", r.body["chatUnread"])
	}

	// paging: 29 more messages (B, stored directly) → 30 in total
	convID := uuid.MustParse(conv)
	if err := e.s.DB.InTenant(ctx, de.tn.ID, func(tx pgx.Tx) error {
		for i := 0; i < 29; i++ {
			enc, err := e.s.chatEncrypt(convID, "msg "+string(rune('a'+i%26)))
			if err != nil {
				return err
			}
			if _, err := store.InsertChatMessage(ctx, tx, de.tn.ID, convID, b, enc, nil); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r = e.do("GET", base+"/messages", nil, ca)
	page := r.body["messages"].([]any)
	if r.code != 200 || len(page) != 25 || r.body["hasMore"] != true {
		t.Fatalf("page 1: %d %d %v", r.code, len(page), r.body["hasMore"])
	}
	oldest := page[0].(map[string]any)["id"].(string)
	if page[24].(map[string]any)["senderId"] != b.String() || page[0].(map[string]any)["at"].(string) > page[24].(map[string]any)["at"].(string) {
		t.Errorf("page order (oldest first): %v … %v", page[0], page[24])
	}
	r = e.do("GET", base+"/messages?before="+oldest, nil, ca)
	page2 := r.body["messages"].([]any)
	if r.code != 200 || len(page2) != 5 || r.body["hasMore"] != false || page2[0].(map[string]any)["id"] != firstID {
		t.Errorf("page 2: %d %v", r.code, r.body)
	}
	if r := e.do("GET", base+"/messages?before="+uuid.NewString(), nil, ca); r.code != 400 {
		t.Errorf("foreign before: %d", r.code)
	}
	if r := e.do("GET", base+"/messages?limit=3", nil, ca); len(r.body["messages"].([]any)) != 3 || r.body["hasMore"] != true {
		t.Errorf("limit: %v", r.body)
	}
	if r := e.do("GET", "/api/chat", nil, ca); r.body["unreadTotal"] != float64(29) {
		t.Errorf("unread of A: %v", r.body["unreadTotal"])
	}

	// photos: upload → send → members only, never via the generic media proxy
	up := e.do("POST", "/api/chat/upload", mtPhotoForm(t), ca)
	key, _ := up.body["key"].(string)
	if up.code != 200 || !strings.HasPrefix(key, de.tn.ID.String()+"/chat/"+a.String()+"/") {
		t.Fatalf("upload: %d %v", up.code, up.body)
	}
	if r := e.do("POST", base+"/messages", map[string]any{"image": key}, cb); r.code != 400 || r.body["error"] != "invalid_image" {
		t.Errorf("someone else's upload: %d %v", r.code, r.body)
	}
	if r := e.do("POST", base+"/messages", map[string]any{"image": de.tn.ID.String() + "/chat/" + a.String() + "/" + uuid.NewString() + ".jpg"}, ca); r.code != 400 {
		t.Errorf("missing upload: %d %v", r.code, r.body)
	}
	r = e.do("POST", base+"/messages", map[string]any{"image": key}, ca)
	img, _ := r.body["image"].(string)
	if r.code != 200 || r.body["text"] != nil || img != "/api/chat/media/"+r.body["id"].(string) {
		t.Fatalf("photo message: %d %v", r.code, r.body)
	}
	if code, ct, body := e.rawGet("GET", img, cb); code != 200 || ct != "image/jpeg" || len(body) == 0 {
		t.Errorf("member loads the photo: %d %s", code, ct)
	}
	if code, _, _ := e.rawGet("GET", img, cc); code != 404 {
		t.Errorf("non-member loads the photo: %d", code)
	}
	if code, _, _ := e.rawGet("GET", "/api/media/"+key, ca); code != 404 {
		t.Errorf("chat photo via the media proxy: %d", code)
	}
	if code, _, _ := e.rawGet("GET", "/api/chat/media/"+firstID, cb); code != 404 {
		t.Errorf("message without photo: %d", code)
	}
	if r := e.do("GET", "/api/chat", nil, cb); r.body["conversations"].([]any)[0].(map[string]any)["last"].(map[string]any)["image"] != true {
		t.Errorf("last message is the photo: %v", r.body)
	}

	// account deletion removes the 1:1 conversation with all messages
	if err := e.s.DB.InTenant(ctx, de.tn.ID, func(tx pgx.Tx) error {
		_, err := store.DeleteUsers(ctx, tx, []uuid.UUID{b})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := de.count(`SELECT (SELECT count(*) FROM chat_conversations WHERE tenant_id=$1) + (SELECT count(*) FROM chat_messages WHERE tenant_id=$1)
		+ (SELECT count(*) FROM chat_members WHERE tenant_id=$1)`, de.tn.ID); n != 0 {
		t.Errorf("chat rows left after deleting B: %d", n)
	}
}

// TestChatFamilyVisibility: family tenants chat with every login both may see; /api/me counts unread messages.
func TestChatFamilyVisibility(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	anna, ca := e.famPlayer(tn, "anna-chat@fam.test")
	bob, cb := e.famPlayer(tn, "bob-chat@fam.test")
	carla, cc := e.famPlayer(tn, "carla-chat@fam.test")
	adminID := e.user(tn, "admin-chat@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	// Bob signed up via Anna's invite link → anchored to each other under the visibility filter
	e.exec(`INSERT INTO referrals (tenant_id, inviter_id, invitee_id, points) VALUES ($1,$2,$3,0)`, tn.ID, anna, bob)
	for _, x := range []struct {
		c    *http.Cookie
		name string
	}{{ca, "Anna"}, {cb, "Bob"}, {cc, "Carla"}} {
		if r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": x.name, "surname": "Chat" + x.name, "gender": "f"}, x.c); r.code != 201 && r.code != 200 {
			t.Fatalf("self person %s: %d %v", x.name, r.code, r.body)
		}
	}
	e.s.Engine.InvalidateDirectory(tn.ID)

	// filter off: everyone with a login
	if ids := chatPeopleIDs(t, e, ca, ""); !ids[bob.String()] || !ids[carla.String()] || ids[anna.String()] {
		t.Errorf("people without filter: %v", ids)
	}
	r := e.do("POST", "/api/chat/direct", map[string]any{"userId": carla}, ca)
	if r.code != 200 {
		t.Fatalf("direct to Carla: %d %v", r.code, r.body)
	}
	toCarla := r.body["id"].(string)
	if r := e.do("POST", "/api/chat/"+toCarla+"/messages", map[string]any{"text": "Hallo Carla"}, ca); r.code != 200 {
		t.Fatalf("send: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/me", nil, cc); r.body["chatUnread"] != float64(1) {
		t.Errorf("chatUnread of Carla: %v", r.body["chatUnread"])
	}

	e.enableFamilyVisibility(tn, cadm, map[string]any{"enabled": true, "default": 5, "max": 5})
	if ids := chatPeopleIDs(t, e, ca, ""); !ids[bob.String()] || ids[carla.String()] {
		t.Errorf("people with filter (Bob anchored, Carla hidden): %v", ids)
	}
	if r := e.do("POST", "/api/chat/direct", map[string]any{"userId": bob}, ca); r.code != 200 {
		t.Errorf("direct to visible Bob: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/chat/direct", map[string]any{"userId": carla}, cb); r.code != 403 || r.body["error"] != "chat_not_available" {
		t.Errorf("Bob → hidden Carla: %d %v", r.code, r.body)
	}
	// the existing conversation stays readable, but nobody can write into it while they can't see each other
	if r := e.do("GET", "/api/chat/"+toCarla+"/messages", nil, cc); r.code != 200 || len(r.body["messages"].([]any)) != 1 {
		t.Errorf("history stays: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/chat/"+toCarla+"/messages", map[string]any{"text": "Noch da?"}, ca); r.code != 403 || r.body["error"] != "chat_not_available" {
		t.Errorf("write to hidden Carla: %d %v", r.code, r.body)
	}
}

// TestChatMinor: players under 14 can only chat right after a 1:1 duel (30-minute window); they get no chat list or
// person search and are never offered to others.
func TestChatMinor(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	anna, ca := e.famPlayer(tn, "anna-minor@fam.test")
	kid, ck := e.famPlayer(tn, "kid-minor@fam.test")
	carla, _ := e.famPlayer(tn, "carla-minor@fam.test")
	for _, x := range []struct {
		c    *http.Cookie
		name string
	}{{ca, "Anna"}, {ck, "Kid"}} {
		if r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": x.name, "surname": "Minor", "gender": "f"}, x.c); r.code != 201 && r.code != 200 {
			t.Fatalf("self person %s: %d %v", x.name, r.code, r.body)
		}
	}
	e.exec(`UPDATE family_persons SET birth_date = (now() - interval '10 years')::date WHERE user_id=$1`, kid)
	e.s.Engine.InvalidateDirectory(tn.ID)
	e.s.Engine.InvalidateKids(tn.ID)

	if r := e.do("GET", "/api/chat", nil, ck); r.code != 200 || r.body["minor"] != true || len(r.body["conversations"].([]any)) != 0 || r.body["unreadTotal"] != float64(0) {
		t.Errorf("list of the minor: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/chat", nil, ca); r.body["minor"] != false {
		t.Errorf("list of an adult: %v", r.body)
	}
	if ids := chatPeopleIDs(t, e, ck, ""); len(ids) != 0 {
		t.Errorf("people for the minor: %v", ids)
	}
	if ids := chatPeopleIDs(t, e, ca, ""); ids[kid.String()] || !ids[carla.String()] {
		t.Errorf("people for Anna (no minors): %v", ids)
	}
	if r := e.do("GET", "/api/me", nil, ck); r.body["chatAvailable"] != false || r.body["chatUnread"] != float64(0) {
		t.Errorf("/me of the minor: %v %v", r.body["chatAvailable"], r.body["chatUnread"])
	}
	if r := e.do("GET", "/api/me", nil, ca); r.body["chatAvailable"] != true {
		t.Errorf("/me of an adult: %v", r.body["chatAvailable"])
	}
	if r := e.do("POST", "/api/chat/direct", map[string]any{"userId": kid}, ca); r.code != 403 || r.body["error"] != "chat_minor" {
		t.Errorf("direct to the minor without a duel: %d %v", r.code, r.body)
	}
	duel := uuid.New()
	e.exec(`INSERT INTO duel_results (tenant_id, duel_id, player_a, player_b, winner, finished_at) VALUES ($1, $2, $3, $4, $3, now() - interval '40 minutes')`,
		tn.ID, uuid.New(), anna, kid)
	if r := e.do("POST", "/api/chat/direct", map[string]any{"userId": kid}, ca); r.code != 403 || r.body["error"] != "chat_minor" {
		t.Errorf("direct after the window: %d %v", r.code, r.body)
	}

	// a duel just finished: the window is open
	e.exec(`INSERT INTO duels (id, tenant_id, player_a, player_b, status, ready_deadline, questions, created_at, started_at, finished_at, winner)
		VALUES ($1, $2, $3, $4, 'finished', now(), '[]', now(), now(), now() - interval '1 minute', $3)`, duel, tn.ID, kid, anna)
	if r := e.do("GET", "/api/duel", nil, ck); r.code != 200 || r.body["duel"] == nil || r.body["duel"].(map[string]any)["chatAllowed"] != true || r.body["duel"].(map[string]any)["chatMinor"] != true {
		t.Errorf("duel view of the minor: %d %v", r.code, r.body["duel"])
	}
	r := e.do("POST", "/api/chat/direct", map[string]any{"userId": anna}, ck)
	if r.code != 200 {
		t.Fatalf("direct inside the window: %d %v", r.code, r.body)
	}
	base := "/api/chat/" + r.body["id"].(string)
	if r := e.do("POST", base+"/messages", map[string]any{"text": "GG!"}, ck); r.code != 200 {
		t.Errorf("minor sends inside the window: %d %v", r.code, r.body)
	}
	if r := e.do("POST", base+"/messages", map[string]any{"text": "Gut gespielt"}, ca); r.code != 200 {
		t.Errorf("adult sends inside the window: %d %v", r.code, r.body)
	}
	if r := e.do("GET", base+"/messages", nil, ck); r.code != 200 || len(r.body["messages"].([]any)) != 2 {
		t.Errorf("minor reads inside the window: %d %v", r.code, r.body)
	}
	if r := e.do("POST", base+"/messages", map[string]any{"text": "Revanche?"}, ck); r.code != 200 {
		t.Errorf("minor sends again: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/chat", nil, ca); len(r.body["conversations"].([]any)) != 1 || r.body["unreadTotal"] != float64(1) {
		t.Errorf("Anna's list inside the window: %v", r.body)
	}
	if r := e.do("GET", "/api/me", nil, ca); r.body["chatUnread"] != float64(1) {
		t.Errorf("Anna's chatUnread inside the window: %v", r.body["chatUnread"])
	}

	// window closed
	e.exec(`UPDATE duels SET finished_at = now() - interval '31 minutes' WHERE id=$1`, duel)
	for _, x := range []struct {
		c    *http.Cookie
		m, p string
	}{{ck, "GET", base + "/messages"}, {ca, "GET", base + "/messages"}, {ck, "POST", base + "/messages"}, {ca, "POST", base + "/messages"}} {
		if r := e.do(x.m, x.p, map[string]any{"text": "noch da?"}, x.c); r.code != 403 || r.body["error"] != "chat_minor" {
			t.Errorf("%s %s after the window: %d %v", x.m, x.p, r.code, r.body)
		}
	}
	if r := e.do("POST", "/api/chat/direct", map[string]any{"userId": kid}, ca); r.code != 403 || r.body["error"] != "chat_minor" {
		t.Errorf("existing conversation after the window: %d %v", r.code, r.body)
	}
	// hidden from the adult outside the window (list and unread counts) …
	if r := e.do("GET", "/api/chat", nil, ca); len(r.body["conversations"].([]any)) != 0 || r.body["unreadTotal"] != float64(0) {
		t.Errorf("Anna's list after the window: %v", r.body)
	}
	if r := e.do("GET", "/api/me", nil, ca); r.body["chatUnread"] != float64(0) {
		t.Errorf("Anna's chatUnread after the window: %v", r.body["chatUnread"])
	}
	if r := e.do("POST", base+"/read", nil, ca); r.code != 200 || r.body["unreadTotal"] != float64(0) {
		t.Errorf("read after the window: %d %v", r.code, r.body)
	}
	// … and back after the next duel (still read)
	e.exec(`INSERT INTO duel_results (tenant_id, duel_id, player_a, player_b, winner, finished_at) VALUES ($1, $2, $3, $4, $3, now())`,
		tn.ID, uuid.New(), kid, anna)
	if r := e.do("GET", "/api/chat", nil, ca); len(r.body["conversations"].([]any)) != 1 || r.body["unreadTotal"] != float64(0) {
		t.Errorf("Anna's list in the next window: %v", r.body)
	}
	if r := e.do("GET", base+"/messages", nil, ck); r.code != 200 {
		t.Errorf("minor reads in the next window: %d %v", r.code, r.body)
	}
}

// TestChatReceipts: ticks of own messages (sent → delivered → read) and the chat_receipt realtime event.
func TestChatReceipts(t *testing.T) {
	de := newDuelEnv(t)
	e := de.manualEnv
	ctx := context.Background()
	a, b := de.ids[0], de.ids[1]
	ca, cb := de.cookies[a], de.cookies[b]
	de.exec(`INSERT INTO duel_results (tenant_id, duel_id, player_a, player_b, winner, finished_at) VALUES ($1, $2, $3, $4, $3, now())`,
		de.tn.ID, uuid.New(), a, b)
	conv := e.do("POST", "/api/chat/direct", map[string]any{"userId": b}, ca).body["id"].(string)
	base := "/api/chat/" + conv
	statuses := func(c *http.Cookie) []any {
		t.Helper()
		r := e.do("GET", base+"/messages", nil, c)
		if r.code != 200 {
			t.Fatalf("messages: %d %v", r.code, r.body)
		}
		var out []any
		for _, m := range r.body["messages"].([]any) {
			out = append(out, m.(map[string]any)["status"])
		}
		return out
	}
	sub := e.s.RDB.Subscribe(ctx, "rt:u:"+a.String())
	t.Cleanup(func() { _ = sub.Close() })
	if _, err := sub.Receive(ctx); err != nil {
		t.Fatal(err)
	}
	ch := sub.Channel()
	receipt := func() map[string]any {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for {
			select {
			case m := <-ch:
				var ev struct {
					Type string         `json:"type"`
					Data map[string]any `json:"data"`
				}
				if json.Unmarshal([]byte(m.Payload), &ev) == nil && ev.Type == "chat_receipt" {
					return ev.Data
				}
			case <-timeout:
				t.Fatal("no chat_receipt event")
				return nil
			}
		}
	}

	if r := e.do("POST", base+"/messages", map[string]any{"text": "eins"}, ca); r.code != 200 || r.body["status"] != "sent" {
		t.Fatalf("send: %d %v", r.code, r.body)
	}
	if st := statuses(ca); len(st) != 1 || st[0] != "sent" {
		t.Errorf("before delivery: %v", st)
	}
	if r := e.do("POST", base+"/delivered", nil, cb); r.code != 200 {
		t.Fatalf("delivered: %d %v", r.code, r.body)
	}
	rc := receipt()
	if rc["conversationId"] != conv || rc["userId"] != b.String() || rc["deliveredAt"] == nil || rc["readAt"] != nil {
		t.Errorf("delivered receipt: %v", rc)
	}
	if st := statuses(ca); st[0] != "delivered" {
		t.Errorf("after the ack: %v", st)
	}
	if r := e.do("GET", "/api/chat", nil, ca); r.body["conversations"].([]any)[0].(map[string]any)["last"].(map[string]any)["status"] != "delivered" {
		t.Errorf("list status: %v", r.body)
	}

	// loading the chat list delivers too
	e.do("POST", base+"/messages", map[string]any{"text": "zwei"}, ca)
	if st := statuses(ca); st[0] != "delivered" || st[1] != "sent" {
		t.Errorf("second message: %v", st)
	}
	e.do("GET", "/api/chat", nil, cb)
	if rc := receipt(); rc["deliveredAt"] == nil || rc["readAt"] != nil {
		t.Errorf("list receipt: %v", rc)
	}
	if st := statuses(ca); st[1] != "delivered" {
		t.Errorf("after B's list: %v", st)
	}
	// GET /api/chat/{id} delivers
	e.do("POST", base+"/messages", map[string]any{"text": "drei"}, ca)
	if r := e.do("GET", base, nil, cb); r.code != 200 || r.body["id"] != conv {
		t.Fatalf("get conversation: %d %v", r.code, r.body)
	}
	receipt()
	if st := statuses(ca); st[2] != "delivered" {
		t.Errorf("after GET conversation: %v", st)
	}

	// read
	if r := e.do("POST", base+"/read", nil, cb); r.code != 200 {
		t.Fatalf("read: %d", r.code)
	}
	if rc := receipt(); rc["readAt"] == nil || rc["deliveredAt"] == nil {
		t.Errorf("read receipt: %v", rc)
	}
	if st := statuses(ca); st[0] != "read" || st[1] != "read" || st[2] != "read" {
		t.Errorf("after read: %v", st)
	}
	// others' messages carry no status
	if st := statuses(cb); st[0] != nil {
		t.Errorf("B sees a status on A's messages: %v", st)
	}
	if r := e.do("POST", "/api/chat/"+uuid.NewString()+"/delivered", nil, cb); r.code != 404 {
		t.Errorf("delivered for a foreign conversation: %d", r.code)
	}
}
