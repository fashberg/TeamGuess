package famview

import (
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// A stranger attaches their own person to an existing family person: invisible until confirmed. A relative the
// player entered themselves counts at once; anchors and social edges keep single persons visible.
func TestSelfAttachmentPending(t *testing.T) {
	stranger, sister := uuid.New(), uuid.New()
	ids := map[string]uuid.UUID{}
	var persons []family.Person
	add := func(name string, user *uuid.UUID, by *uuid.UUID) {
		ids[name] = uuid.New()
		persons = append(persons, family.Person{ID: ids[name], Kind: family.KindPerson, GivenName: name, UserID: user, CreatedBy: by})
	}
	add("Dad", nil, &sister)
	add("Sister", &sister, &sister)
	add("Aunt", nil, &sister)
	add("Stranger", &stranger, &stranger)
	add("Kid", nil, &stranger)
	add("Friend", nil, &sister)
	rel := func(kind, a, b string, by uuid.UUID, pending bool) family.Relation {
		return family.Normalize(family.Relation{ID: uuid.New(), Kind: kind, A: ids[a], B: ids[b], CreatedBy: &by, ModPending: pending})
	}
	rels := []family.Relation{
		rel(family.RelParent, "Dad", "Sister", sister, false),
		rel(family.RelSibling, "Dad", "Aunt", sister, false),
		rel(family.RelParent, "Dad", "Stranger", stranger, true), // self-attachment, not moderated (even if confirmed_at is set)
		rel(family.RelParent, "Stranger", "Kid", stranger, true), // own entry: counts
		rel(family.RelFriend, "Sister", "Friend", sister, false),
	}
	g := family.New(persons, rels)
	anchors := []store.FamilyAnchor{{ID: uuid.New(), UserID: stranger, PersonID: ids["Kid"], Kind: store.AnchorCreated}}
	v := Build(g, anchors, stranger, 5)
	if v.Sees(ids["Dad"]) || v.Sees(ids["Aunt"]) || !v.Sees(ids["Kid"]) || !v.Sees(ids["Stranger"]) {
		t.Errorf("unconfirmed self-attachment must not open the family: dad %v aunt %v kid %v", v.Sees(ids["Dad"]), v.Sees(ids["Aunt"]), v.Sees(ids["Kid"]))
	}
	if v := Build(g, anchors, sister, 5); v.Sees(ids["Stranger"]) || !v.Sees(ids["Aunt"]) || !v.Sees(ids["Friend"]) {
		t.Errorf("sister: stranger hidden, aunt and friend visible")
	}
	rels[2].ModPending = false // approved by a moderator or confirmed by the other side
	g = family.New(persons, rels)
	if v := Build(g, anchors, stranger, 5); !v.Sees(ids["Dad"]) || !v.Sees(ids["Aunt"]) {
		t.Error("confirmed attachment counts")
	}
	if v := Build(g, anchors, stranger, 1); v.Sees(ids["Aunt"]) || !v.Sees(ids["Dad"]) {
		t.Error("radius 1: dad yes, aunt (3 steps) no")
	}
	if v := Build(g, nil, uuid.New(), 5); v.Count() != 0 {
		t.Errorf("user without person and anchors sees nobody, got %d", v.Count())
	}
}

// A pending claim: the claimer sees their own person (and what they entered themselves) but not its family until the
// claim is confirmed.
func TestClaimPending(t *testing.T) {
	claimer, creator := uuid.New(), uuid.New()
	mom, me, sis, own := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	persons := []family.Person{
		{ID: mom, Kind: family.KindPerson, GivenName: "Mom", CreatedBy: &creator},
		{ID: me, Kind: family.KindPerson, GivenName: "Me", UserID: &claimer, CreatedBy: &creator, ClaimPending: true},
		{ID: sis, Kind: family.KindPerson, GivenName: "Sis", CreatedBy: &creator},
		{ID: own, Kind: family.KindPerson, GivenName: "Own", CreatedBy: &claimer},
	}
	rels := []family.Relation{
		family.Normalize(family.Relation{ID: uuid.New(), Kind: family.RelParent, A: mom, B: me, CreatedBy: &creator}),
		family.Normalize(family.Relation{ID: uuid.New(), Kind: family.RelParent, A: mom, B: sis, CreatedBy: &creator}),
	}
	anchors := []store.FamilyAnchor{{ID: uuid.New(), UserID: claimer, PersonID: own, Kind: store.AnchorCreated}}
	v := Build(family.New(persons, rels), anchors, claimer, 5)
	if !v.Sees(me) || !v.Sees(own) || v.Sees(mom) || v.Sees(sis) {
		t.Errorf("pending: me %v own %v mom %v sis %v", v.Sees(me), v.Sees(own), v.Sees(mom), v.Sees(sis))
	}
	persons[1].ClaimPending = false
	if v := Build(family.New(persons, rels), anchors, claimer, 5); !v.Sees(mom) || !v.Sees(sis) || !v.Sees(own) {
		t.Error("confirmed claim opens the family")
	}
}

// Friends and godchildren bring their close circle along (partners, parents and their partners, children, siblings);
// further relatives of the friend, the friend's own friends and the circle of a colleague stay hidden.
func TestFriendCircleVisible(t *testing.T) {
	me := uuid.New()
	ids := map[string]uuid.UUID{}
	var persons []family.Person
	for _, n := range []string{"Me", "Friend", "FPartner", "FMom", "FStepdad", "FKid", "FSis", "FGrandma", "FFriend", "Godkid", "GMom", "Colleague", "CWife"} {
		ids[n] = uuid.New()
		p := family.Person{ID: ids[n], Kind: family.KindPerson, GivenName: n}
		if n == "Me" {
			p.UserID = &me
		}
		persons = append(persons, p)
	}
	rel := func(kind, a, b string, current bool) family.Relation {
		r := family.Relation{ID: uuid.New(), Kind: kind, A: ids[a], B: ids[b], Status: family.StatusCurrent}
		if !current {
			r.Status = family.StatusFormer
		}
		return family.Normalize(r)
	}
	rels := []family.Relation{
		rel(family.RelFriend, "Me", "Friend", true),
		rel(family.RelPartner, "Friend", "FPartner", true),
		rel(family.RelParent, "FMom", "Friend", true),
		rel(family.RelPartner, "FMom", "FStepdad", true),
		rel(family.RelParent, "Friend", "FKid", true),
		rel(family.RelParent, "FMom", "FSis", true),
		rel(family.RelParent, "FGrandma", "FMom", true),
		rel(family.RelFriend, "Friend", "FFriend", true),
		rel(family.RelGodparent, "Me", "Godkid", true),
		rel(family.RelParent, "GMom", "Godkid", true),
		rel(family.RelColleague, "Me", "Colleague", true),
		rel(family.RelPartner, "Colleague", "CWife", true),
	}
	v := Build(family.New(persons, rels), nil, me, 5)
	for _, n := range []string{"Friend", "FPartner", "FMom", "FStepdad", "FKid", "FSis", "Godkid", "GMom", "Colleague"} {
		if !v.Sees(ids[n]) {
			t.Errorf("%s must be visible", n)
		}
	}
	for _, n := range []string{"FGrandma", "FFriend", "CWife"} {
		if v.Sees(ids[n]) {
			t.Errorf("%s must stay hidden", n)
		}
	}
}

// The friends of a person are visible to the person's parents, siblings, current partner and children – not to the
// sibling's partner or children, not to an ex-partner.
func TestFriendsOfInnerFamily(t *testing.T) {
	ids := map[string]uuid.UUID{}
	users := map[string]uuid.UUID{}
	var persons []family.Person
	for _, n := range []string{"Jonas", "Freund", "Patenkind", "Mutter", "Ida", "Daniel", "Kind", "Mia", "Sohn", "Ex", "FreundMama"} {
		ids[n], users[n] = uuid.New(), uuid.New()
		u := users[n]
		persons = append(persons, family.Person{ID: ids[n], Kind: family.KindPerson, GivenName: n, UserID: &u})
	}
	rel := func(kind, a, b string, status string) family.Relation {
		return family.Normalize(family.Relation{ID: uuid.New(), Kind: kind, A: ids[a], B: ids[b], Status: status})
	}
	rels := []family.Relation{
		rel(family.RelFriend, "Jonas", "Freund", ""),
		rel(family.RelGodparent, "Jonas", "Patenkind", ""),
		rel(family.RelParent, "FreundMama", "Freund", ""),
		rel(family.RelParent, "Mutter", "Jonas", ""), rel(family.RelParent, "Mutter", "Ida", ""),
		rel(family.RelPartner, "Ida", "Daniel", family.StatusCurrent), rel(family.RelParent, "Ida", "Kind", ""),
		rel(family.RelPartner, "Jonas", "Mia", family.StatusCurrent), rel(family.RelParent, "Jonas", "Sohn", ""),
		rel(family.RelPartner, "Jonas", "Ex", family.StatusFormer),
	}
	g := family.New(persons, rels)
	for n, want := range map[string]bool{"Mutter": true, "Ida": true, "Mia": true, "Sohn": true, "Daniel": false, "Kind": false, "Ex": false} {
		for _, x := range []string{"Freund", "Patenkind"} {
			if got := Build(g, nil, users[n], 3).Sees(ids[x]); got != want {
				t.Errorf("%s sees Jonas's %s: %v, want %v", n, x, got, want)
			}
		}
	}
	// the friend's family: only the partner (and Jonas himself)
	for n, want := range map[string]bool{"Jonas": true, "Mia": true, "Ida": false, "Mutter": false, "Sohn": false} {
		if got := Build(g, nil, users[n], 3).Sees(ids["FreundMama"]); got != want {
			t.Errorf("%s sees the friend's mother: %v, want %v", n, got, want)
		}
	}
}
