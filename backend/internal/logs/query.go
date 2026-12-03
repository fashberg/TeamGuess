package logs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Filter: shared filter of the log viewer endpoints (all conditions are AND-combined).
type Filter struct {
	From, To   *time.Time
	TenantIDs  []uuid.UUID
	NoTenant   bool // "none" in the tenant list: rows without tenant
	Levels     []string
	Categories []string
	Actions    []string
	Critical   bool
	User       *uuid.UUID
	IP         string // prefix
	Q          string // case-insensitive substring
}

// ParamError: invalid query parameter (→ 400 with Code).
type ParamError struct{ Code string }

func (e ParamError) Error() string { return e.Code }

// Filter dimensions (facets/groups).
const (
	DimTenant   = "tenant"
	DimLevel    = "level"
	DimCategory = "category"
	DimAction   = "action"
)

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ParseFilter reads from, to, tenant, level, category, action, critical, user, ip and q.
func ParseFilter(v url.Values) (Filter, error) {
	var f Filter
	parseTime := func(key string) (*time.Time, error) {
		s := strings.TrimSpace(v.Get(key))
		if s == "" {
			return nil, nil
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return nil, ParamError{"bad_" + key}
		}
		return &t, nil
	}
	var err error
	if f.From, err = parseTime("from"); err != nil {
		return f, err
	}
	if f.To, err = parseTime("to"); err != nil {
		return f, err
	}
	for _, s := range splitList(v.Get("tenant")) {
		if s == "none" {
			f.NoTenant = true
			continue
		}
		id, err := uuid.Parse(s)
		if err != nil {
			return f, ParamError{"bad_tenant"}
		}
		f.TenantIDs = append(f.TenantIDs, id)
	}
	for _, s := range splitList(v.Get("level")) {
		switch s {
		case LevelDebug, LevelInfo, LevelWarn, LevelError:
			f.Levels = append(f.Levels, s)
		default:
			return f, ParamError{"bad_level"}
		}
	}
	for _, s := range splitList(v.Get("category")) {
		switch s {
		case CategorySystem, CategoryRequest, CategoryAuth, CategoryAudit:
			f.Categories = append(f.Categories, s)
		default:
			return f, ParamError{"bad_category"}
		}
	}
	f.Actions = splitList(v.Get("action"))
	f.Critical = v.Get("critical") == "true"
	if s := strings.TrimSpace(v.Get("user")); s != "" {
		id, err := uuid.Parse(s)
		if err != nil {
			return f, ParamError{"bad_user"}
		}
		f.User = &id
	}
	f.IP = strings.TrimSpace(v.Get("ip"))
	f.Q = strings.TrimSpace(v.Get("q"))
	return f, nil
}

// likeEscape escapes LIKE wildcards (default escape character backslash).
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// where builds the WHERE clause over alias l, skipping the dimension exclude (faceting). Arguments are appended
// to args; placeholders continue from len(*args).
func (f Filter) where(exclude string, args *[]any) string {
	var conds []string
	arg := func(v any) string {
		*args = append(*args, v)
		return "$" + strconv.Itoa(len(*args))
	}
	if f.From != nil {
		conds = append(conds, "l.ts >= "+arg(*f.From))
	}
	if f.To != nil {
		conds = append(conds, "l.ts <= "+arg(*f.To))
	}
	if exclude != DimTenant && (len(f.TenantIDs) > 0 || f.NoTenant) {
		var or []string
		if len(f.TenantIDs) > 0 {
			or = append(or, "l.tenant_id = ANY("+arg(f.TenantIDs)+")")
		}
		if f.NoTenant {
			or = append(or, "l.tenant_id IS NULL")
		}
		conds = append(conds, "("+strings.Join(or, " OR ")+")")
	}
	if exclude != DimLevel && len(f.Levels) > 0 {
		conds = append(conds, "l.level = ANY("+arg(f.Levels)+")")
	}
	if exclude != DimCategory && len(f.Categories) > 0 {
		conds = append(conds, "l.category = ANY("+arg(f.Categories)+")")
	}
	if exclude != DimAction && len(f.Actions) > 0 {
		conds = append(conds, "l.action = ANY("+arg(f.Actions)+")")
	}
	if f.Critical {
		conds = append(conds, "l.critical")
	}
	if f.User != nil {
		conds = append(conds, "l.user_id = "+arg(*f.User))
	}
	if f.IP != "" {
		conds = append(conds, "l.remote_ip LIKE "+arg(likeEscape(f.IP)+"%"))
	}
	if f.Q != "" {
		p := arg("%" + likeEscape(f.Q) + "%")
		conds = append(conds, fmt.Sprintf("(l.action ILIKE %[1]s OR l.path ILIKE %[1]s OR l.tenant_slug ILIKE %[1]s"+
			" OR l.remote_ip ILIKE %[1]s OR l.attrs::text ILIKE %[1]s)", p))
	}
	if len(conds) == 0 {
		return "TRUE"
	}
	return strings.Join(conds, " AND ")
}

// levelOrder sorts levels by severity.
const levelOrder = `CASE l.level WHEN 'debug' THEN 0 WHEN 'info' THEN 1 WHEN 'warn' THEN 2 ELSE 3 END`

var sortExprs = map[string]string{
	"ts":       "l.ts",
	"level":    levelOrder,
	"tenant":   "coalesce(t.name, l.tenant_slug)",
	"action":   "l.action",
	"user":     "coalesce(u.display_name, u.email)",
	"ip":       "l.remote_ip",
	"category": "l.category",
}

// Item: one row of the list endpoint.
type Item struct {
	ID         int64           `json:"id"`
	TS         time.Time       `json:"ts"`
	Level      string          `json:"level"`
	Category   string          `json:"category"`
	Critical   bool            `json:"critical"`
	Action     string          `json:"action"`
	TenantID   *uuid.UUID      `json:"tenantId"`
	TenantSlug *string         `json:"tenantSlug"`
	TenantName *string         `json:"tenantName"`
	UserID     *uuid.UUID      `json:"userId"`
	UserName   *string         `json:"userName"`
	UserEmail  *string         `json:"userEmail"`
	IP         *string         `json:"ip"`
	Method     *string         `json:"method"`
	Path       *string         `json:"path"`
	RequestID  *string         `json:"requestId"`
	Attrs      json.RawMessage `json:"attrs"`
}

// ListOptions: sorting and paging of List.
type ListOptions struct {
	Sort   string // ts|level|tenant|action|user|ip|category (default ts)
	Dir    string // asc|desc (default desc)
	Limit  int    // default 100, max 500
	Offset int
}

const (
	defaultLimit = 100
	maxLimit     = 500
)

// List returns the filtered page and the total number of matching rows.
func List(ctx context.Context, db DB, f Filter, o ListOptions) ([]Item, int, error) {
	expr, ok := sortExprs[o.Sort]
	if !ok {
		expr = sortExprs["ts"]
	}
	dir := "DESC"
	if strings.EqualFold(o.Dir, "asc") {
		dir = "ASC"
	}
	if o.Limit <= 0 {
		o.Limit = defaultLimit
	}
	o.Limit = min(o.Limit, maxLimit)
	o.Offset = max(o.Offset, 0)

	var args []any
	where := f.where("", &args)
	var total int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM system_logs l WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	n := len(args)
	args = append(args, o.Limit, o.Offset)
	rows, err := db.Query(ctx, fmt.Sprintf(`
		SELECT l.id, l.ts, l.level, l.category, l.critical, l.action, l.tenant_id, coalesce(t.slug, l.tenant_slug), t.name,
		       l.user_id, u.display_name, u.email, l.remote_ip, l.method, l.path, l.request_id, l.attrs
		FROM system_logs l
		LEFT JOIN tenants t ON t.id = l.tenant_id
		LEFT JOIN users u ON u.id = l.user_id
		WHERE %s
		ORDER BY %s %s NULLS LAST, l.id %s
		LIMIT $%d OFFSET $%d`, where, expr, dir, dir, n+1, n+2), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var it Item
		var attrs []byte
		if err := rows.Scan(&it.ID, &it.TS, &it.Level, &it.Category, &it.Critical, &it.Action, &it.TenantID, &it.TenantSlug,
			&it.TenantName, &it.UserID, &it.UserName, &it.UserEmail, &it.IP, &it.Method, &it.Path, &it.RequestID, &attrs); err != nil {
			return nil, 0, err
		}
		it.Attrs = json.RawMessage(attrs)
		if len(it.Attrs) == 0 {
			it.Attrs = json.RawMessage(`{}`)
		}
		items = append(items, it)
	}
	return items, total, rows.Err()
}

// TenantCount / ValueCount: facet entries.
type TenantCount struct {
	ID    *uuid.UUID `json:"id"`
	Slug  *string    `json:"slug"`
	Name  *string    `json:"name"`
	Count int        `json:"count"`
}

type ValueCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type Facets struct {
	Tenants    []TenantCount `json:"tenants"`
	Levels     []ValueCount  `json:"levels"`
	Categories []ValueCount  `json:"categories"`
	Actions    []ValueCount  `json:"actions"`
}

const maxActionFacets = 300

// GetFacets counts per dimension under the current filter without that dimension's own condition.
func GetFacets(ctx context.Context, db DB, f Filter) (Facets, error) {
	out := Facets{Tenants: []TenantCount{}, Levels: []ValueCount{}, Categories: []ValueCount{}, Actions: []ValueCount{}}

	var args []any
	where := f.where(DimTenant, &args)
	rows, err := db.Query(ctx, `
		SELECT l.tenant_id, coalesce(t.slug, max(l.tenant_slug)), t.name, count(*)
		FROM system_logs l LEFT JOIN tenants t ON t.id = l.tenant_id
		WHERE `+where+`
		GROUP BY l.tenant_id, t.slug, t.name
		ORDER BY count(*) DESC`, args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var c TenantCount
		if err := rows.Scan(&c.ID, &c.Slug, &c.Name, &c.Count); err != nil {
			rows.Close()
			return out, err
		}
		out.Tenants = append(out.Tenants, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	values := func(dim, col, order string, limit int) ([]ValueCount, error) {
		var args []any
		where := f.where(dim, &args)
		q := fmt.Sprintf(`SELECT %[1]s, count(*) FROM system_logs l WHERE %[2]s GROUP BY %[1]s ORDER BY %[3]s`, col, where, order)
		if limit > 0 {
			q += fmt.Sprintf(" LIMIT %d", limit)
		}
		rows, err := db.Query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		res := []ValueCount{}
		for rows.Next() {
			var v ValueCount
			if err := rows.Scan(&v.Value, &v.Count); err != nil {
				return nil, err
			}
			res = append(res, v)
		}
		return res, rows.Err()
	}
	if out.Levels, err = values(DimLevel, "l.level", "max("+levelOrder+") DESC", 0); err != nil {
		return out, err
	}
	if out.Categories, err = values(DimCategory, "l.category", "count(*) DESC, 1", 0); err != nil {
		return out, err
	}
	if out.Actions, err = values(DimAction, "l.action", "count(*) DESC, 1", maxActionFacets); err != nil {
		return out, err
	}
	return out, nil
}

// Group: one row of the groups endpoint; only the requested dimensions are set.
type Group map[string]any

const maxGroups = 1000

// ParseDims validates the "by" parameter (1–3 distinct dimensions, order = nesting).
func ParseDims(s string) ([]string, error) {
	dims := splitList(s)
	if len(dims) == 0 || len(dims) > 3 {
		return nil, ParamError{"bad_by"}
	}
	seen := map[string]bool{}
	for _, d := range dims {
		switch d {
		case DimTenant, DimLevel, DimAction, DimCategory:
		default:
			return nil, ParamError{"bad_by"}
		}
		if seen[d] {
			return nil, ParamError{"bad_by"}
		}
		seen[d] = true
	}
	return dims, nil
}

// Groups counts the filtered rows per combination of dims (sorted by count, max. 1000 groups).
func Groups(ctx context.Context, db DB, f Filter, dims []string) ([]Group, error) {
	var sel, group []string
	for _, d := range dims {
		switch d {
		case DimTenant:
			sel = append(sel, "l.tenant_id", "coalesce(t.slug, max(l.tenant_slug))", "t.name")
			group = append(group, "l.tenant_id", "t.slug", "t.name")
		case DimLevel:
			sel = append(sel, "l.level")
			group = append(group, "l.level")
		case DimAction:
			sel = append(sel, "l.action")
			group = append(group, "l.action")
		case DimCategory:
			sel = append(sel, "l.category")
			group = append(group, "l.category")
		}
	}
	var args []any
	where := f.where("", &args)
	rows, err := db.Query(ctx, fmt.Sprintf(`
		SELECT %s, count(*), min(l.ts), max(l.ts)
		FROM system_logs l LEFT JOIN tenants t ON t.id = l.tenant_id
		WHERE %s
		GROUP BY %s
		ORDER BY count(*) DESC, max(l.ts) DESC
		LIMIT %d`, strings.Join(sel, ", "), where, strings.Join(group, ", "), maxGroups), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var tenantID *uuid.UUID
		var tenantSlug, tenantName *string
		var level, action, category string
		var count int
		var first, last time.Time
		var dest []any
		for _, d := range dims {
			switch d {
			case DimTenant:
				dest = append(dest, &tenantID, &tenantSlug, &tenantName)
			case DimLevel:
				dest = append(dest, &level)
			case DimAction:
				dest = append(dest, &action)
			case DimCategory:
				dest = append(dest, &category)
			}
		}
		dest = append(dest, &count, &first, &last)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		g := Group{"count": count, "first": first, "last": last}
		for _, d := range dims {
			switch d {
			case DimTenant:
				g["tenantId"], g["tenantSlug"], g["tenantName"] = tenantID, tenantSlug, tenantName
			case DimLevel:
				g["level"] = level
			case DimAction:
				g["action"] = action
			case DimCategory:
				g["category"] = category
			}
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
