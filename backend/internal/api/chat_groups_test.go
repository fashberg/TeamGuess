package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// groupMsgs: the messages of a conversation as seen by c (fails on non-200).
func groupMsgs(t *testing.T, e *manualEnv, c *http.Cookie, conv string) []map[string]any {
	t.Helper()
	r := e.do("GET", "/api/chat/"+conv+"/messages?limit=100", nil, c)
	if r.code != 200 {
		t.Fatalf("messages: %d %v", r.code, r.body)
	}
	var out []map[string]any
	for _, m := range r.body["messages"].([]any) {
		out = append(out, m.(map[string]any))
	}
	return out
}

func sysTypes(ms []map[string]any) []string {
	var out []string
	for _, m := range ms {
		if s, ok := m["system"].(map[string]any); ok {
			out = append(out, s["type"].(string))
		}
	}
	return out
}

func texts(ms []map[string]any) []string {
	var out []string
	for _, m := range ms {
		if s, ok := m["text"].(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// TestChatGroupsCompany: groups are a family feature.
func TestChatGroupsCompany(t *testing.T) {
	de := newDuelEnv(t)
	a, b := de.ids[0], de.ids[1]
	if r := de.req("POST", "/api/chat/groups", a, map[string]any{"title": "Team", "memberIds": []uuid.UUID{b}}); r.code != 403 || r.body["error"] != "chat_not_available" {
		t.Fatalf("company group: %d %v", r.code, r.body)
	}
}

// TestChatGroups: create (validation, under-14 refusal, visibility filter), people picker flags, moderator rights and
// limit, history visibility (visible_from in messages, list, unread, media), removing, leaving with automatic
// moderator hand-over, deletion of the empty group with its picture, read receipts and the privacy purge.
func TestChatGroups(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Basic, false)
	anna, ca := e.famPlayer(tn, "anna-grp@fam.test")
	bob, cb := e.famPlayer(tn, "bob-grp@fam.test")
	carla, cc := e.famPlayer(tn, "carla-grp@fam.test")
	dora, cd := e.famPlayer(tn, "dora-grp@fam.test")
	eve, ce := e.famPlayer(tn, "eve-grp@fam.test")
	finn, cf := e.famPlayer(tn, "finn-grp@fam.test")
	kid, ck := e.famPlayer(tn, "kid-grp@fam.test")
	adminID := e.user(tn, "admin-grp@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	e.exec(`INSERT INTO referrals (tenant_id, inviter_id, invitee_id, points) VALUES ($1,$2,$3,0)`, tn.ID, anna, bob)
	for _, x := range []struct {
		c    *http.Cookie
		name string
	}{{ca, "Anna"}, {cb, "Bob"}, {cc, "Carla"}, {cd, "Dora"}, {ce, "Eve"}, {cf, "Finn"}, {ck, "Kid"}} {
		if r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": x.name, "surname": "Grp" + x.name, "gender": "f"}, x.c); r.code != 201 && r.code != 200 {
			t.Fatalf("self person %s: %d %v", x.name, r.code, r.body)
		}
	}
	e.exec(`UPDATE family_persons SET birth_date = (now() - interval '10 years')::date WHERE user_id=$1`, kid)
	e.s.Engine.InvalidateDirectory(tn.ID)
	e.s.Engine.InvalidateKids(tn.ID)

	// ---- create
	if r := e.do("POST", "/api/chat/groups", map[string]any{"title": "  ", "memberIds": []uuid.UUID{bob}}, ca); r.code != 400 || r.body["error"] != "title_missing" {
		t.Errorf("no title: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/chat/groups", map[string]any{"title": strings.Repeat("x", 61), "memberIds": []uuid.UUID{bob}}, ca); r.code != 400 || r.body["error"] != "title_too_long" {
		t.Errorf("long title: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/chat/groups", map[string]any{"title": "Fam", "memberIds": []uuid.UUID{anna}}, ca); r.code != 400 || r.body["error"] != "members_missing" {
		t.Errorf("only myself: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/chat/groups", map[string]any{"title": "Fam", "memberIds": []uuid.UUID{bob, kid}}, ca); r.code != 403 || r.body["error"] != "chat_minor" {
		t.Errorf("with a minor: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/chat/groups", map[string]any{"title": "Fam", "memberIds": []uuid.UUID{bob}}, ck); r.code != 403 || r.body["error"] != "chat_minor" {
		t.Errorf("minor creates: %d %v", r.code, r.body)
	}
	r := e.do("POST", "/api/chat/groups", map[string]any{"title": " Familie  Grp ", "memberIds": []uuid.UUID{bob, carla, bob}}, ca)
	if r.code != 200 || r.body["kind"] != "group" || r.body["title"] != "Familie Grp" || r.body["role"] != "moderator" || len(r.body["members"].([]any)) != 2 {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	g := r.body["id"].(string)
	base := "/api/chat/" + g
	lb := e.do("GET", "/api/chat", nil, cb)
	if convs := lb.body["conversations"].([]any); len(convs) != 1 || convs[0].(map[string]any)["role"] != "member" ||
		convs[0].(map[string]any)["last"].(map[string]any)["system"].(map[string]any)["type"] != "created" || lb.body["unreadTotal"] != float64(0) {
		t.Errorf("Bob's list: %v", lb.body)
	}

	// ---- people picker for groups
	pr := e.rawReq("GET", "/api/chat/people?group=1&conversation="+g, "", "", nil, ca)
	body := pr.Body.String()
	if pr.Code != 200 || strings.Contains(body, kid.String()) { // under 14: never offered
		t.Errorf("people (group): %d %s", pr.Code, body)
	}
	if !strings.Contains(body, bob.String()) || !strings.Contains(body, `"blocked":"member"`) {
		t.Errorf("people (members marked): %s", body)
	}
	if ids := chatPeopleIDs(t, e, ca, ""); ids[kid.String()] {
		t.Errorf("1:1 people list the minor: %v", ids)
	}

	// ---- messages, sender names, non-moderators
	if r := e.do("POST", base+"/messages", map[string]any{"text": "Hallo alle"}, ca); r.code != 200 {
		t.Fatalf("send: %d %v", r.code, r.body)
	}
	ms := groupMsgs(t, e, cb, g)
	if len(ms) != 2 || ms[1]["senderName"] == nil || ms[1]["text"] != "Hallo alle" || ms[0]["system"].(map[string]any)["actor"].(map[string]any)["userId"] != anna.String() {
		t.Errorf("Bob's messages: %v", ms)
	}
	if r := e.do("GET", "/api/chat", nil, cb); r.body["unreadTotal"] != float64(1) {
		t.Errorf("Bob's unread: %v", r.body)
	}
	if r := e.do("PATCH", base+"/group", map[string]any{"title": "Neu"}, cb); r.code != 403 || r.body["error"] != "chat_not_moderator" {
		t.Errorf("member renames: %d %v", r.code, r.body)
	}
	if r := e.do("POST", base+"/members", map[string]any{"userIds": []uuid.UUID{dora}}, cb); r.code != 403 {
		t.Errorf("member adds: %d %v", r.code, r.body)
	}
	if r := e.do("GET", base+"/group", nil, cd); r.code != 404 {
		t.Errorf("non-member info: %d", r.code)
	}

	// a photo message and an old message (10 days ago) for the history tests
	up := e.do("POST", "/api/chat/upload", mtPhotoForm(t), ca)
	pm := e.do("POST", base+"/messages", map[string]any{"image": up.body["key"]}, ca)
	if pm.code != 200 {
		t.Fatalf("photo: %d %v", pm.code, pm.body)
	}
	img := pm.body["image"].(string)
	old := e.do("POST", base+"/messages", map[string]any{"text": "Ganz alt"}, cb)
	e.exec(`UPDATE chat_messages SET created_at = now() - interval '10 days' WHERE id=$1`, old.body["id"])

	// ---- adding with history choices
	if r := e.do("POST", base+"/members", map[string]any{"userIds": []uuid.UUID{dora}, "history": "days", "days": 0}, ca); r.code != 400 {
		t.Errorf("bad days: %d", r.code)
	}
	if r := e.do("POST", base+"/members", map[string]any{"userIds": []uuid.UUID{kid}}, ca); r.code != 403 || r.body["error"] != "chat_minor" {
		t.Errorf("add minor: %d %v", r.code, r.body)
	}
	if r := e.do("POST", base+"/members", map[string]any{"userIds": []uuid.UUID{dora}}, ca); r.code != 200 || len(r.body["added"].([]any)) != 1 {
		t.Fatalf("add Dora (only new): %d %v", r.code, r.body)
	}
	if ms := groupMsgs(t, e, cd, g); len(ms) != 1 || sysTypes(ms)[0] != "added" {
		t.Errorf("Dora sees only her 'added' event: %v", ms)
	}
	if code, _, _ := e.rawGet("GET", img, cd); code != 404 {
		t.Errorf("Dora loads an old photo: %d", code)
	}
	if code, _, _ := e.rawGet("GET", img, cb); code != 200 {
		t.Errorf("Bob loads the photo: %d", code)
	}
	if r := e.do("GET", base+"/messages?before="+old.body["id"].(string), nil, cd); r.code != 400 {
		t.Errorf("Dora pages from a hidden message: %d", r.code)
	}
	ld := e.do("GET", "/api/chat", nil, cd)
	if ld.body["unreadTotal"] != float64(0) || ld.body["conversations"].([]any)[0].(map[string]any)["last"].(map[string]any)["system"] == nil {
		t.Errorf("Dora's list: %v", ld.body)
	}
	if r := e.do("POST", base+"/members", map[string]any{"userIds": []uuid.UUID{eve}, "history": "all"}, ca); r.code != 200 {
		t.Fatalf("add Eve: %d %v", r.code, r.body)
	}
	if got := texts(groupMsgs(t, e, ce, g)); len(got) != 2 || got[0] != "Ganz alt" {
		t.Errorf("Eve sees the whole history: %v", got)
	}
	if r := e.do("GET", "/api/chat", nil, ce); r.body["unreadTotal"] != float64(0) {
		t.Errorf("shared history isn't unread: %v", r.body)
	}
	if code, _, _ := e.rawGet("GET", img, ce); code != 200 {
		t.Errorf("Eve loads the photo: %d", code)
	}
	if r := e.do("POST", base+"/members", map[string]any{"userIds": []uuid.UUID{finn}, "history": "days", "days": 3}, ca); r.code != 200 {
		t.Fatalf("add Finn: %d %v", r.code, r.body)
	}
	if got := texts(groupMsgs(t, e, cf, g)); len(got) != 1 || got[0] != "Hallo alle" {
		t.Errorf("Finn sees the last 3 days: %v", got)
	}

	// ---- moderators: limit 4, last one stays
	for _, u := range []uuid.UUID{bob, carla, dora} {
		if r := e.do("PUT", base+"/members/"+u.String()+"/role", map[string]any{"moderator": true}, ca); r.code != 200 {
			t.Fatalf("promote: %d %v", r.code, r.body)
		}
	}
	if r := e.do("PUT", base+"/members/"+eve.String()+"/role", map[string]any{"moderator": true}, cb); r.code != 409 || r.body["error"] != "chat_moderator_limit" {
		t.Errorf("fifth moderator: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", base+"/members/"+carla.String()+"/role", map[string]any{"moderator": false}, cb); r.code != 200 {
		t.Errorf("demote Carla: %d %v", r.code, r.body)
	}
	if r := e.do("PATCH", base+"/group", map[string]any{"title": "Umbenannt"}, cb); r.code != 200 {
		t.Errorf("moderator Bob renames: %d %v", r.code, r.body)
	}
	if r := e.do("GET", base, nil, cc); r.body["title"] != "Umbenannt" {
		t.Errorf("renamed title: %v", r.body)
	}

	// ---- remove
	if r := e.do("DELETE", base+"/members/"+dora.String(), nil, cc); r.code != 403 {
		t.Errorf("member removes: %d", r.code)
	}
	if r := e.do("DELETE", base+"/members/"+dora.String(), nil, ca); r.code != 200 {
		t.Fatalf("remove Dora: %d %v", r.code, r.body)
	}
	if r := e.do("GET", base+"/messages", nil, cd); r.code != 404 {
		t.Errorf("removed Dora reads: %d", r.code)
	}
	info := e.do("GET", base+"/group", nil, cc)
	if info.code != 200 || len(info.body["members"].([]any)) != 5 || info.body["hasMessages"] != true || info.body["role"] != "member" {
		t.Errorf("info: %d %v", info.code, info.body)
	}

	// ---- picture: moderators upload, members only
	if r := e.do("PUT", base+"/group/photo", mtPhotoForm(t), cc); r.code != 403 {
		t.Errorf("member sets the picture: %d %v", r.code, r.body)
	}
	ph := e.do("PUT", base+"/group/photo", mtPhotoForm(t), ca)
	photo, _ := ph.body["photo"].(string)
	if ph.code != 200 || !strings.HasPrefix(photo, base+"/group/photo?v=") {
		t.Fatalf("picture: %d %v", ph.code, ph.body)
	}
	if code, ct, _ := e.rawGet("GET", photo, cc); code != 200 || ct != "image/jpeg" {
		t.Errorf("member loads the picture: %d %s", code, ct)
	}
	if code, _, _ := e.rawGet("GET", photo, cd); code != 404 {
		t.Errorf("non-member loads the picture: %d", code)
	}

	// ---- read receipts: blue only when everyone read
	sent := e.do("POST", base+"/messages", map[string]any{"text": "Wer liest?"}, ca)
	status := func() any {
		ms := groupMsgs(t, e, ca, g)
		for _, m := range ms {
			if m["id"] == sent.body["id"] {
				return m["status"]
			}
		}
		return nil
	}
	for _, c := range []*http.Cookie{cb, cc, ce} {
		e.do("POST", base+"/read", nil, c)
	}
	if st := status(); st == "read" {
		t.Errorf("read before Finn read: %v", st)
	}
	e.do("POST", base+"/read", nil, cf)
	if st := status(); st != "read" {
		t.Errorf("after everyone read: %v", st)
	}

	// ---- leaving: auto moderator, empty group deleted with its picture
	r = e.do("POST", "/api/chat/groups", map[string]any{"title": "Zu zweit", "memberIds": []uuid.UUID{bob}}, ca)
	g2 := r.body["id"].(string)
	up2 := e.do("PUT", "/api/chat/"+g2+"/group/photo", mtPhotoForm(t), ca)
	if up2.code != 200 {
		t.Fatalf("picture g2: %d %v", up2.code, up2.body)
	}
	if r := e.do("POST", "/api/chat/"+g2+"/leave", nil, ca); r.code != 200 || r.body["deleted"] != false {
		t.Fatalf("Anna leaves: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/chat/"+g2+"/group", nil, cb); r.code != 200 || r.body["role"] != "moderator" {
		t.Errorf("Bob became moderator: %d %v", r.code, r.body)
	}
	if st := sysTypes(groupMsgs(t, e, cb, g2)); strings.Join(st, ",") != "created,photo,left,moderator_auto" {
		t.Errorf("g2 timeline: %v", st)
	}
	var key string
	if err := e.s.DB.Sys.QueryRow(ctx, `SELECT photo_key FROM chat_conversations WHERE id=$1`, g2).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if r := e.do("DELETE", "/api/chat/"+g2+"/members/"+bob.String(), nil, cb); r.code != 200 || r.body["deleted"] != true {
		t.Fatalf("last member leaves: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM chat_conversations WHERE id=$1`, g2); n != 0 {
		t.Errorf("empty group kept: %d", n)
	}
	if e.exists(key) {
		t.Errorf("group picture kept")
	}

	// ---- visibility filter: only people both may see
	e.enableFamilyVisibility(tn, cadm, map[string]any{"enabled": true, "default": 5, "max": 5})
	if r := e.do("POST", "/api/chat/groups", map[string]any{"title": "Gefiltert", "memberIds": []uuid.UUID{bob, carla}}, ca); r.code != 403 || r.body["error"] != "chat_not_available" {
		t.Errorf("hidden member: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/chat/groups", map[string]any{"title": "Gefiltert", "memberIds": []uuid.UUID{bob}}, ca); r.code != 200 {
		t.Errorf("visible member: %d %v", r.code, r.body)
	}

	// ---- privacy purge: the person leaves all groups
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := store.PurgeGameData(ctx, tx, anna)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM chat_members m JOIN chat_conversations c ON c.id = m.conversation_id WHERE m.user_id=$1 AND c.kind='group'`, anna); n != 0 {
		t.Errorf("group memberships after the purge: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM chat_members WHERE conversation_id=$1 AND role='moderator'`, g); n == 0 {
		t.Errorf("group without moderator after the purge")
	}
}
