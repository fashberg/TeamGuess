package seed

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// FamilyImport: one-off import of an existing family tree into a family tenant (`server import-family <slug>`
// with JSON on stdin). Admin source → no points; idempotent (existing persons are matched by name + birth date,
// existing relations are skipped). People with an email get a player login (no invitation mail is sent).
type FamilyImport struct {
	Persons []struct {
		Key       string  `json:"key"`
		Given     string  `json:"given"`
		Surname   string  `json:"surname"`
		Maiden    string  `json:"maiden"`
		Gender    string  `json:"gender"`   // m | f | x
		Birth     *string `json:"birth"`    // YYYY-MM-DD, --MM-DD (day/month) or YYYY (year only)
		Death     *string `json:"death"`    // same forms as birth
		Deceased  bool    `json:"deceased"` // deceased without known date (optional)
		Residence *string `json:"residence"`
		Email     *string `json:"email"`
		Photo     string  `json:"photo"` // base64 image (optional) – set only if the person has no photo yet
		// PhotoReplace: also store Photo if the person already has a photo, as long as that photo has no kept
		// original (re-import of photos stored before originals were kept: original + new centered crop).
		PhotoReplace bool `json:"photoReplace"`
	} `json:"persons"`
	Relations []struct {
		Kind    string `json:"kind"` // parent (a is parent of b) | partner | sibling | godparent (a is godparent of b) | friend | colleague | neighbor | boss (a is boss of b)
		A       string `json:"a"`
		B       string `json:"b"`
		Married bool   `json:"married"`
		Former  bool   `json:"former"`
	} `json:"relations"`
}

// FamilyImportResult: what the import did (printed by the CLI).
type FamilyImportResult struct {
	PersonsCreated, PersonsExisting, Logins, LoginsLinked, RelationsCreated, RelationsExisting, Photos int
	PhotosReplaced                                                                                     int // of Photos: replaced photos without original (photoReplace)
	Skipped                                                                                            []string
}

// parseDay: a person date ("YYYY-MM-DD", "--MM-DD" or "YYYY"; empty or invalid → nil).
func parseDay(s *string) *family.PDate {
	if s == nil {
		return nil
	}
	d, err := family.ParsePDate(*s)
	if err != nil {
		return nil
	}
	return d
}

// importPhoto stores a photo for a person without one (square, resized, EXIF removed – like an upload; the original
// is kept for re-cropping). replace: a photo without kept original is replaced (see PhotoReplace).
// Persons that get a login later keep the key; the login mirrors the person's photo.
// Returns the replaced key (to delete after the commit).
func importPhoto(ctx context.Context, tx pgx.Tx, st storage.Store, tenantID, personID uuid.UUID, b64 string, replace bool) (*string, error) {
	cur, err := store.GetFamilyPerson(ctx, tx, personID)
	if err != nil {
		return nil, err
	}
	if cur.PhotoKey != nil {
		if !replace {
			return nil, errPhotoExists
		}
		if _, _, err := storage.LoadOriginal(ctx, st, *cur.PhotoKey); err == nil {
			return nil, errOriginalExists
		}
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, err
	}
	img, err := storage.PreparePhoto(data, nil)
	if err != nil {
		return nil, err
	}
	owner := personID
	if cur.UserID != nil {
		owner = *cur.UserID
	}
	key := storage.VersionedPhotoKey(tenantID, owner)
	if err := storage.PutPhoto(ctx, st, key, img, true); err != nil {
		return nil, err
	}
	if err := store.SetFamilyPersonPhoto(ctx, tx, personID, &key); err != nil {
		_ = storage.DeletePhoto(ctx, st, key)
		return nil, err
	}
	return cur.PhotoKey, nil
}

var (
	errPhotoExists    = errors.New("already has a photo")
	errOriginalExists = errors.New("already has a photo with kept original (re-crop it in the app)")
)

// ImportFamily runs the import in one transaction of the tenant.
func ImportFamily(ctx context.Context, d *db.DB, st storage.Store, slug string, r io.Reader) (FamilyImportResult, error) {
	ctx = store.WithAuditActor(ctx, store.AuditActor{Source: store.AuditSrcImport, Name: "CLI import"}) // audit log
	var res FamilyImportResult
	var in FamilyImport
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return res, fmt.Errorf("read JSON: %w", err)
	}
	t, err := store.GetTenantBySlug(ctx, d.Sys, slug)
	if err != nil {
		return res, fmt.Errorf("tenant %q: %w", slug, err)
	}
	if !t.IsFamily() {
		return res, errors.New("not a family tenant")
	}
	var replaced []string // photo keys replaced via photoReplace – deleted after the commit
	err = d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		budget, err := plans.NewObjectBudget(ctx, tx, t)
		if err != nil {
			return err
		}
		ids := map[string]uuid.UUID{}
		now := time.Now()
		// existing persons by name + birth date (both empty counts as equal) → re-runs don't duplicate
		existing, err := store.ListFamilyPersons(ctx, tx)
		if err != nil {
			return err
		}
		sameDay := func(x, y *family.PDate) bool {
			return (x == nil && y == nil) || (x != nil && y != nil && *x == *y)
		}
		find := func(given, surname string, birth *family.PDate) uuid.UUID {
			for _, e := range existing {
				if strings.EqualFold(strings.TrimSpace(e.GivenName), strings.TrimSpace(given)) &&
					strings.EqualFold(strings.TrimSpace(e.Surname), strings.TrimSpace(surname)) && sameDay(e.Birth, birth) {
					return e.ID
				}
			}
			return uuid.Nil
		}
		for _, p := range in.Persons {
			birth := parseDay(p.Birth)
			gender := p.Gender
			if gender != family.GenderMale && gender != family.GenderFemale {
				gender = family.GenderNeutral
			}
			if id := find(p.Given, p.Surname, birth); id != uuid.Nil {
				ids[p.Key] = id
				res.PersonsExisting++
				if p.Deceased {
					if err := store.SetFamilyPersonDeceased(ctx, tx, id); err != nil {
						return err
					}
				}
			} else {
				row := store.FamilyPerson{Kind: family.KindPerson, GivenName: p.Given, Surname: p.Surname, MaidenName: p.Maiden,
					Gender: gender, Birth: birth, Death: parseDay(p.Death), Deceased: p.Deceased, Source: store.FamilySourceAdmin, ConfirmedAt: &now}
				if p.Residence != nil {
					row.Residence = *p.Residence
				}
				if !budget.Take() {
					return plans.LimitError{Limit: plans.LimitObjects, Max: *plans.Effective(t).Objects}
				}
				created, err := store.InsertFamilyPerson(ctx, tx, t.ID, row)
				if err != nil {
					return fmt.Errorf("person %s %s: %w", p.Given, p.Surname, err)
				}
				ids[p.Key] = created.ID
				res.PersonsCreated++
			}
			if p.Photo != "" {
				if old, err := importPhoto(ctx, tx, st, t.ID, ids[p.Key], p.Photo, p.PhotoReplace); err != nil {
					res.Skipped = append(res.Skipped, fmt.Sprintf("photo %s %s: %v", p.Given, p.Surname, err))
				} else {
					res.Photos++
					if old != nil {
						replaced = append(replaced, *old)
						res.PhotosReplaced++
					}
				}
			}
			if p.Email == nil || strings.TrimSpace(*p.Email) == "" {
				continue
			}
			// player login (no mail): reuse an existing account of the tenant, otherwise create one
			person, err := store.GetFamilyPerson(ctx, tx, ids[p.Key])
			if err != nil {
				return err
			}
			if person.UserID != nil {
				continue
			}
			email := strings.ToLower(strings.TrimSpace(*p.Email))
			var uid uuid.UUID
			if u, err := store.GetUserByEmail(ctx, tx, t.ID, email); err == nil {
				if _, err := store.GetFamilyPersonByUser(ctx, tx, u.ID); err == nil {
					res.Skipped = append(res.Skipped, fmt.Sprintf("login %s already linked to another person", email))
					continue
				}
				uid = u.ID
				res.LoginsLinked++
			} else if errors.Is(err, store.ErrNotFound) {
				if uid, err = store.CreateUser(ctx, tx, t.ID, nil, email, strings.TrimSpace(p.Given+" "+p.Surname), store.RolePlayer); err != nil {
					return fmt.Errorf("login %s: %w", email, err)
				}
				res.Logins++
			} else {
				return err
			}
			if err := store.LinkFamilyPerson(ctx, tx, ids[p.Key], &uid); err != nil {
				return fmt.Errorf("link %s: %w", email, err)
			}
		}
		for _, rr := range in.Relations {
			a, b := ids[rr.A], ids[rr.B]
			if a == uuid.Nil || b == uuid.Nil {
				res.Skipped = append(res.Skipped, fmt.Sprintf("relation %s %s-%s: unknown person", rr.Kind, rr.A, rr.B))
				continue
			}
			rel := family.Relation{Kind: rr.Kind, A: a, B: b, Married: rr.Married}
			if rr.Former {
				rel.Status = family.StatusFormer
			}
			rel = family.Normalize(rel)
			g, err := store.LoadFamilyGraph(ctx, tx)
			if err != nil {
				return err
			}
			if _, err := g.Validate(rel, family.ValidateOpts{}); err != nil {
				var ve *family.ValidationError
				if errors.As(err, &ve) && ve.Code == family.ErrRelationExists {
					res.RelationsExisting++
					continue
				}
				res.Skipped = append(res.Skipped, fmt.Sprintf("relation %s %s-%s: %v", rr.Kind, rr.A, rr.B, err))
				continue
			}
			if _, err := store.InsertFamilyRelation(ctx, tx, t.ID, store.FamilyRelation{Kind: rel.Kind, AID: rel.A, BID: rel.B,
				Status: rel.Status, Married: rel.Married, ConfirmedAt: &now}); err != nil {
				return fmt.Errorf("relation %s %s-%s: %w", rr.Kind, rr.A, rr.B, err)
			}
			res.RelationsCreated++
		}
		return nil
	})
	if err == nil {
		for _, k := range replaced {
			_ = storage.DeletePhoto(ctx, st, k)
		}
		slog.Info("family import", "tenant", slug, "persons", res.PersonsCreated, "existing", res.PersonsExisting,
			"logins", res.Logins, "relations", res.RelationsCreated, "photos", res.Photos, "photosReplaced", res.PhotosReplaced,
			"skipped", len(res.Skipped))
	}
	return res, err
}
