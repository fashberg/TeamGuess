package game

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// ---- Learning trainer: state per player (in-process cache) ----
//
// Knowledge isn't reloaded per question: a cache entry (switch + knowledge) lives for trainerTTL
// and is updated directly on every answer (write-through after the commit). With multiple API instances
// an entry is at most trainerTTL old – that only shifts weights, never the correctness of a question.
// Changes of the switch (settings) invalidate the entry.

const (
	trainerTTL      = 2 * time.Minute
	trainerCacheMax = 8192
)

type trainerEntry struct {
	enabled bool       // the player's switch
	know    *Knowledge // nil if turned off (then not loaded)
	loaded  time.Time
}

type trainerCache struct {
	mu sync.Mutex
	m  map[uuid.UUID]trainerEntry
}

func (c *trainerCache) get(user uuid.UUID) (trainerEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.m[user]
	if ok && time.Since(t.loaded) >= trainerTTL {
		delete(c.m, user)
		return trainerEntry{}, false
	}
	return t, ok
}

func (c *trainerCache) put(user uuid.UUID, t trainerEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[uuid.UUID]trainerEntry{}
	}
	if len(c.m) >= trainerCacheMax { // discard expired ones, if necessary everything (rare, only with very many players)
		for id, x := range c.m {
			if time.Since(x.loaded) >= trainerTTL {
				delete(c.m, id)
			}
		}
		if len(c.m) >= trainerCacheMax {
			clear(c.m)
		}
	}
	c.m[user] = t
}

// update: apply an answer to an existing entry (without entry: the next selection reloads).
func (c *trainerCache) update(user, subject uuid.UUID, f KnowFacet, it KnowItem) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.m[user]; ok && t.know != nil {
		t.know = t.know.with(subject, f, it)
		c.m[user] = t
	}
}

func (c *trainerCache) drop(user uuid.UUID) {
	c.mu.Lock()
	delete(c.m, user)
	c.mu.Unlock()
}

// TrainerActive: the tenant allows the learning trainer AND the person hasn't turned it off.
func TrainerActive(tenant store.Tenant, playerEnabled bool) bool {
	return tenant.Settings.LearnTrainerEnabled() && playerEnabled
}

// Trainer returns whether the learning trainer is in effect, and the knowledge if so (cached).
func (e *Engine) Trainer(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (bool, *Knowledge, error) {
	if !tenant.Settings.LearnTrainerEnabled() {
		return false, nil, nil // tenant off: no query, the person's switch doesn't matter
	}
	if t, ok := e.trainer.get(userID); ok {
		return t.enabled, t.know, nil
	}
	on, err := store.LearnTrainerSetting(ctx, tx, userID)
	if err != nil {
		return false, nil, err
	}
	t := trainerEntry{enabled: on, loaded: time.Now()}
	if on {
		rows, err := store.LoadKnowledge(ctx, tx, userID)
		if err != nil {
			return false, nil, err
		}
		t.know = NewKnowledge(rows)
	}
	e.trainer.put(userID, t)
	return t.enabled, t.know, nil
}

// InvalidateTrainer: after the switch is changed in the settings.
func (e *Engine) InvalidateTrainer(userID uuid.UUID) { e.trainer.drop(userID) }

// knowledgeUpdate: result of a recorded answer (applied to the cache after the commit).
type knowledgeUpdate struct {
	subject uuid.UUID
	facet   KnowFacet
	item    KnowItem
}

// recordKnowledge records an answer to an auto-generated question (only with the trainer active).
func (e *Engine) recordKnowledge(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID, template string, subject uuid.UUID, result string) (*knowledgeUpdate, error) {
	f := FacetOf(template)
	if f == FacetNone {
		return nil, nil
	}
	if on, _, err := e.Trainer(ctx, tx, tenant, userID); err != nil || !on {
		return nil, err
	}
	row, err := store.RecordKnowledge(ctx, tx, tenant.ID, userID, subject, f.String(), result, MasteryStreak)
	if err != nil {
		return nil, err
	}
	return &knowledgeUpdate{subject: subject, facet: f, item: knowItemOf(row)}, nil
}

// KnowledgeSummary: learning progress for the profile.
type KnowledgeSummary struct {
	Active        bool                     `json:"active"`
	TenantEnabled bool                     `json:"tenantEnabled"`
	Enabled       bool                     `json:"enabled"` // the person's switch
	People        int                      `json:"people"`  // colleagues in the directory (excluding the person themselves)
	Facets        map[string]FacetProgress `json:"facets,omitempty"`
}

func (e *Engine) KnowledgeSummary(ctx context.Context, tenant store.Tenant, userID uuid.UUID) (KnowledgeSummary, error) {
	s := KnowledgeSummary{TenantEnabled: tenant.Settings.LearnTrainerEnabled()}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		on, err := store.LearnTrainerSetting(ctx, tx, userID)
		if err != nil {
			return err
		}
		s.Enabled = on
		if s.Active = TrainerActive(tenant, on); !s.Active {
			return nil
		}
		_, know, err := e.Trainer(ctx, tx, tenant, userID)
		if err != nil {
			return err
		}
		dir, _, err := e.ViewerDirectory(ctx, tx, tenant, userID) // visibility filter: only visible subjects count
		if err != nil {
			return err
		}
		s.People = len(dir.Users)
		if dir.byID[userID] != nil {
			s.People--
		}
		s.Facets = know.Progress(dir, userID, tenant.Settings.Shortcodes)
		return nil
	})
	return s, err
}
