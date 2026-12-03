package api

// Admin mode of an MCP connection: like the app's admin mode (admin_mode.go), but per OAuth grant – switching it on
// in the assistant doesn't elevate the app and vice versa. Off by default, valid for adminModeTTL. Only admins and
// moderators get the admin_mode tool; their tool calls then run with the real role (requireAuth, server.go).

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/teamguess/backend/internal/store"
)

func mcpAdminModeKey(grant string) string { return "mcpadmin:" + grant }

func (s *Server) mcpAdminMode(ctx context.Context, grant string) bool {
	v, err := s.RDB.Get(ctx, mcpAdminModeKey(grant)).Result()
	return err == nil && v == "1"
}

func toolAdminMode(m *mcpSession, raw json.RawMessage) (any, error) {
	var in struct {
		On *bool `json:"on"`
	}
	if err := parseArgs(raw, &in); err != nil {
		return nil, err
	}
	ctx := m.r.Context()
	if in.On != nil {
		var err error
		if *in.On {
			err = m.s.RDB.Set(ctx, mcpAdminModeKey(m.grant), "1", adminModeTTL).Err()
		} else {
			err = m.s.RDB.Del(ctx, mcpAdminModeKey(m.grant)).Err()
		}
		if err != nil {
			return nil, err
		}
		m.p.Elevated = *in.On
		slog.InfoContext(ctx, "audit: admin mode", "on", *in.On, "role", m.p.Role, "by", m.p.UserID, "via", "mcp", "grant", m.grant)
	}
	out := map[string]any{"adminMode": m.p.Elevated, "role": m.p.Role}
	if m.p.Elevated && !m.t.IsFamily() {
		out["note"] = "Admin mode is on: the user's " + m.p.Role + " rights apply. Switch it off when done."
	} else if m.p.Elevated {
		out["note"] = "Admin mode is on: the whole family is visible and the user's " + m.p.Role + " rights apply. Switch it off when done."
	} else if store.IsStaffRole(m.p.Role) {
		out["note"] = "Admin mode is off: the user acts like every player."
	}
	return out, nil
}
