package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Family tenants: POST /api/admin/users (Admin → Users → "Person hinzufügen") always ends with a login that is linked
// to a family person – never a login without person and never a duplicate person:
//
//	{familyPersonId, email, role, invite?|copyLink?}  → link a new login to that existing person (alive, no pet, not
//	    excluded, without a used login – an unused login of the person is reused: new address and role). The name
//	    comes from the person; the email is required.
//	{givenName, surname, familyGender?, familyRelation?: {kind, otherId, married?, status?, half?, force?}, email?, role,
//	    invite?|copyLink?}  → new user + new family person (source admin, not moderated) linked to it, plus the first
//	    relation ("the new person is <kind> of otherId", same vocabulary and validation as the admin add-person flow).
//
// Plan limits: a new login with a new person is one new people record (plans.CheckNewUser); linking an existing person
// takes over its record, so only the role's seat is checked (like the family invitation, family_invite.go).

// adminFamilyUserInput: the family-only fields of POST /api/admin/users.
type adminFamilyUserInput struct {
	FamilyPersonID *uuid.UUID `json:"familyPersonId"`
	FamilyGender   string     `json:"familyGender"` // new person: m | f | x (default: from the relation kind)
	FamilyRelation *struct {
		Kind    string    `json:"kind"`    // UI vocabulary: the NEW person is <kind> of otherId
		OtherID uuid.UUID `json:"otherId"` //
		Married *bool     `json:"married"`
		Status  string    `json:"status"`
		Half    bool      `json:"half"`
		Force   bool      `json:"force"` // skip the plausibility rules (family.IsSoft) after "Trotzdem speichern"
	} `json:"familyRelation"`
}

// adminFamilyCtx loads the family context of the acting admin in admin mode (full rights, no moderation, no points).
func (s *Server) adminFamilyCtx(ctx context.Context, tx pgx.Tx, t store.Tenant, p auth.Principal) (*famCtx, error) {
	return s.loadFamCtx(ctx, tx, t, p.UserID, p.Role, true)
}

// adminLinkExistingFamilyLogin creates (or reuses the unused) login of an existing family person with email and role.
// Returns the user and whether an existing unused login was reused.
func (s *Server) adminLinkExistingFamilyLogin(ctx context.Context, tx pgx.Tx, t store.Tenant, p auth.Principal, personID uuid.UUID,
	email, role string) (store.User, bool, error) {
	c, err := s.adminFamilyCtx(ctx, tx, t, p)
	if err != nil {
		return store.User{}, false, err
	}
	person, err := c.invitableCheck(personID, reusableLogin(ctx, tx), true)
	if err != nil {
		return store.User{}, false, err
	}
	if person.Kind != family.KindPerson {
		return store.User{}, false, errStatus(http.StatusConflict, "not_invitable")
	}
	if ex, err := store.GetUserByEmail(ctx, tx, t.ID, email); err == nil {
		if person.UserID == nil || ex.ID != *person.UserID {
			if ex.DeletedAt != nil {
				return store.User{}, false, errEmailDeleted
			}
			return store.User{}, false, errEmailExists
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.User{}, false, err
	}
	if person.UserID == nil {
		// linking takes over the person's people record (a person without login counts itself) → only the seat
		if err := plans.CheckUserChange(ctx, tx, t, store.User{}, store.User{Role: role, AccountEnabled: true}); err != nil {
			return store.User{}, false, err
		}
		uid, err := store.CreateUser(ctx, tx, t.ID, nil, email, person.DisplayName(), role)
		if err != nil {
			return store.User{}, false, err
		}
		if err := store.LinkFamilyPerson(ctx, tx, personID, &uid); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return store.User{}, false, errStatus(http.StatusConflict, "already_has_login")
			}
			return store.User{}, false, err
		}
		u, err := store.GetUser(ctx, tx, uid)
		return u, false, err
	}
	// unused login of the person (earlier link or invitation): new address and the chosen role
	cur, err := store.GetUser(ctx, tx, *person.UserID)
	if err != nil {
		return store.User{}, false, err
	}
	if !strings.EqualFold(cur.Email, email) {
		if err := store.SetUserEmail(ctx, tx, cur.ID, email); err != nil {
			return store.User{}, false, err
		}
	}
	if cur.Role != role {
		if err := plans.CheckRole(ctx, tx, t, cur, role); err != nil {
			return store.User{}, false, err
		}
		if err := store.SetUserRole(ctx, tx, cur.ID, role); err != nil {
			return store.User{}, false, err
		}
	}
	u, err := store.GetUser(ctx, tx, cur.ID)
	return u, true, err
}

// adminCreateFamilyPersonFor creates the family person of the freshly created login u (name from the form), links it
// and records the optional first relation. Staff entries are not moderated and earn no points.
func (s *Server) adminCreateFamilyPersonFor(ctx context.Context, tx pgx.Tx, t store.Tenant, p auth.Principal, u store.User,
	given, surname string, in adminFamilyUserInput) (uuid.UUID, []string, error) {
	c, err := s.adminFamilyCtx(ctx, tx, t, p)
	if err != nil {
		return uuid.Nil, nil, err
	}
	gender := in.FamilyGender
	if gender == "" || gender == family.GenderNeutral {
		if in.FamilyRelation != nil {
			if g := genderFromRelKind(in.FamilyRelation.Kind); g != "" {
				gender = g
			}
		}
	}
	if gender == "" {
		gender = family.GenderNeutral
	}
	if !oneOf(gender, family.GenderMale, family.GenderFemale, family.GenderNeutral) {
		return uuid.Nil, nil, errStatus(http.StatusBadRequest, "invalid_gender")
	}
	if in.FamilyRelation != nil && in.FamilyRelation.Kind == "pet" {
		return uuid.Nil, nil, errStatus(http.StatusConflict, family.ErrPetRelation)
	}
	row := store.FamilyPerson{Kind: family.KindPerson, Gender: gender, GivenName: strings.TrimSpace(given),
		Surname: strings.TrimSpace(surname), CreatedBy: &p.UserID, Source: store.FamilySourceAdmin}
	created, err := store.InsertFamilyPerson(ctx, tx, t.ID, row)
	if err != nil {
		if errors.Is(err, store.ErrDuplicatePerson) {
			return uuid.Nil, nil, errStatus(http.StatusConflict, "duplicate_person")
		}
		return uuid.Nil, nil, err
	}
	if err := store.LinkFamilyPerson(ctx, tx, created.ID, &u.ID); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return uuid.Nil, nil, errStatus(http.StatusConflict, "already_has_login")
		}
		return uuid.Nil, nil, err
	}
	if in.FamilyRelation == nil {
		return created.ID, nil, nil
	}
	created.UserID = &u.ID
	c.addPerson(created, created.ToFamily())
	var res familyWriteResult
	rel := in.FamilyRelation
	rin := relationInput{Kind: rel.Kind, PersonID: created.ID, OtherID: rel.OtherID, Married: rel.Married, Status: rel.Status,
		Half: rel.Half, Force: rel.Force, noPoints: true}
	if err := s.createRelations(ctx, tx, c, rin, &res); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return uuid.Nil, nil, errStatus(http.StatusNotFound, "relation_person_not_found")
		}
		return uuid.Nil, nil, err
	}
	return created.ID, res.warnings, nil
}

// adminUserFamilyPersons: users.id → linked live family person (id + display name) for the users list.
func adminUserFamilyPersons(ctx context.Context, tx pgx.Tx) (map[uuid.UUID]adminFamilyRef, error) {
	persons, err := store.ListFamilyPersons(ctx, tx)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]adminFamilyRef{}
	for _, p := range persons {
		if p.UserID != nil {
			out[*p.UserID] = adminFamilyRef{ID: p.ID, Name: p.DisplayName()}
		}
	}
	return out, nil
}

// adminFamilyRef: the family person linked to a login (family tenants, Admin → Users).
type adminFamilyRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}
