package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
)

// GET /api/family/today: today's anniversaries (birthdays, weddings, days of death) for the home page card.
// "Today" is the tenant's local date; only persons the viewer may see, private birth dates of others are skipped.

type todayPerson struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Photo  *string   `json:"photo,omitempty"`
	Gender string    `json:"gender,omitempty"` // m | f | x (death day: "er/sie wäre …")
}

type todayEvent struct {
	Kind    string        `json:"kind"` // birthday | wedding | death
	Persons []todayPerson `json:"persons"`
	Years   *int          `json:"years"` // null: the year of the date is unknown (day/month-only date)
	Self    bool          `json:"self"`
	// death only, when the birth date is known (and visible): age at death and the age they would turn this year
	AgeAtDeath *int `json:"ageAtDeath,omitempty"`
	AgeToday   *int `json:"ageToday,omitempty"`
}

func optInt(v int, ok bool) *int {
	if !ok {
		return nil
	}
	return &v
}

var todayKindOrder = map[string]int{"birthday": 0, "wedding": 1, "death": 2}

func (s *Server) familyToday(w http.ResponseWriter, r *http.Request) {
	var out map[string]any
	_ = s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		out = map[string]any{"date": c.now.Format("2006-01-02"), "events": c.todayEvents(c.now)}
		return nil
	}) && writeOK(w, out)
}

// todayRef: the person as shown on the card (display name, photo unless private for the viewer).
func (c *famCtx) todayRef(p *family.Person) todayPerson {
	ref := todayPerson{ID: p.ID, Name: p.DisplayName()}
	if !p.IsPrivate(family.FieldPhoto) || c.canSeePrivate(p) {
		ref.Photo = nilIfBlank(p.PhotoKey)
	}
	return ref
}

// todayEvents: anniversaries on the calendar day of `on` (self events first, then birthday, wedding, death; by name).
func (c *famCtx) todayEvents(on time.Time) []todayEvent {
	events := []todayEvent{}
	for id, p := range c.g.Persons {
		if !c.sees(id) {
			continue
		}
		// partial dates: birthdays and days of death need day and month; the years only with a known year
		if ok, years, yearsOK := family.PDateAnniversary(p.Birth, on); ok && !p.Deceased &&
			(!p.IsPrivate(family.FieldBirthDate) || c.canSeePrivate(p)) {
			events = append(events, todayEvent{Kind: "birthday", Persons: []todayPerson{c.todayRef(p)},
				Years: optInt(years, yearsOK), Self: c.isMe(id)})
		}
		if ok, years, yearsOK := family.PDateAnniversary(p.Death, on); ok {
			ev := todayEvent{Kind: "death", Persons: []todayPerson{c.todayRef(p)}, Years: optInt(years, yearsOK)}
			ev.Persons[0].Gender = p.Gender
			// ages need both years (year-only dates count from January 1)
			if b, d := p.BirthAt(), p.DeathAt(); b != nil && d != nil && (!p.IsPrivate(family.FieldBirthDate) || c.canSeePrivate(p)) {
				atDeath, today := family.YearsBetween(*b, *d), family.YearsBetween(*b, on)
				ev.AgeAtDeath, ev.AgeToday = &atDeath, &today
			}
			events = append(events, ev)
		}
	}
	for _, rel := range c.rels {
		if rel.Kind != family.RelPartner || !rel.Married || rel.Status == family.StatusFormer || !c.sees(rel.AID) || !c.sees(rel.BID) {
			continue
		}
		a, b := c.g.Person(rel.AID), c.g.Person(rel.BID)
		if a == nil || b == nil {
			continue
		}
		var date *time.Time // civil and church wedding on the same day: one event (the older date counts)
		for _, d := range []*time.Time{rel.CivilDate, rel.ChurchDate} {
			if d != nil && family.IsAnniversary(*d, on) && (date == nil || d.Before(*date)) {
				date = d
			}
		}
		if date == nil {
			continue
		}
		persons := []todayPerson{c.todayRef(a), c.todayRef(b)}
		sort.Slice(persons, func(i, j int) bool { return strings.ToLower(persons[i].Name) < strings.ToLower(persons[j].Name) })
		events = append(events, todayEvent{Kind: "wedding", Persons: persons, Years: optInt(family.AnniversaryYears(*date, on), true),
			Self: c.isMe(rel.AID) || c.isMe(rel.BID)})
	}
	sort.SliceStable(events, func(i, j int) bool {
		a, b := events[i], events[j]
		if a.Self != b.Self {
			return a.Self
		}
		if a.Kind != b.Kind {
			return todayKindOrder[a.Kind] < todayKindOrder[b.Kind]
		}
		x, y := strings.ToLower(a.Persons[0].Name), strings.ToLower(b.Persons[0].Name)
		if x != y {
			return x < y
		}
		return a.Persons[0].ID.String() < b.Persons[0].ID.String()
	})
	return events
}
