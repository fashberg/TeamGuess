package game

import (
	"container/list"
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Distance cache: per (tenant, player) one byte array (half steps, aligned with the directory people sorted
// by ID). Tiers:
//  1. in-process LRU (distLRUSize entries),
//  2. Redis `dist:<tenant>:<user>:<fingerprint>` (TTL distTTL; multiple API instances, restarts),
//  3. computation via BFS (O(n), ~0.1 ms for 2000 people – see BenchmarkComputeDistances).
// The directory fingerprint (people, managers, departments, locations) is part of the key: every
// relevant change (import, sync, profile change → InvalidateDirectory or 5-minute reload) produces new
// keys, old ones expire via TTL. An explicit invalidation is therefore not needed.

const (
	distTTL     = 6 * time.Hour
	distLRUSize = 4096
)

// distVersion: bump when the distance computation changes (cached arrays of the old algorithm are ignored).
const distVersion = "2"

func distKey(tenantID, userID uuid.UUID, fp uint64) string {
	return "dist" + distVersion + ":" + tenantID.String() + ":" + userID.String() + ":" + strconv.FormatUint(fp, 36)
}

type distLRU struct {
	mu    sync.Mutex
	ll    *list.List
	items map[string]*list.Element
}

type distItem struct {
	key  string
	half []uint8
}

func (c *distLRU) get(key string) ([]uint8, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		return nil, false
	}
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.ll.MoveToFront(el)
	return el.Value.(*distItem).half, true
}

func (c *distLRU) put(key string, half []uint8) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items, c.ll = map[string]*list.Element{}, list.New()
	}
	if el, ok := c.items[key]; ok {
		el.Value.(*distItem).half = half
		c.ll.MoveToFront(el)
		return
	}
	c.items[key] = c.ll.PushFront(&distItem{key, half})
	for c.ll.Len() > distLRUSize {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.items, last.Value.(*distItem).key)
	}
}

// Distances returns the (cached) distances of the player in the current directory; nil if
// the person is not in the directory. Redis errors are not fatal (then it is computed).
func (e *Engine) Distances(ctx context.Context, tenantID uuid.UUID, dir *Directory, userID uuid.UUID) *Distances {
	key := distKey(tenantID, userID, dir.Fingerprint())
	if half, ok := e.dist.get(key); ok {
		if ds := dir.distancesFrom(half); ds != nil {
			return ds
		}
	}
	if e.RDB != nil {
		if b, err := e.RDB.Get(ctx, key).Bytes(); err == nil {
			if ds := dir.distancesFrom(b); ds != nil {
				e.dist.put(key, b)
				return ds
			}
		}
	}
	ds := dir.ComputeDistances(userID)
	if ds == nil {
		return nil
	}
	e.dist.put(key, ds.half)
	if e.RDB != nil {
		if err := e.RDB.Set(ctx, key, ds.half, distTTL).Err(); err != nil {
			slog.Debug("distance cache", "err", err)
		}
	}
	return ds
}

// WarmDistances builds the distance cache asynchronously on login (doesn't block the login).
func (e *Engine) WarmDistances(tenantID, userID uuid.UUID) {
	if e == nil || e.DB == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
			dir, err := e.Directory(ctx, tx, tenantID)
			if err != nil {
				return err
			}
			e.Distances(ctx, tenantID, dir, userID)
			return nil
		})
		if err != nil {
			slog.Warn("distance warm-up", "err", err)
		}
	}()
}
