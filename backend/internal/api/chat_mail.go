package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/store"
)

// ---- Daily email about unread chat messages ----
//
// jobs.KindChatMail runs hourly per open tenant during the day (jobs.ChatMailSlot, tenant's local time) and calls
// RunChatMailDigest: users with unread chat messages older than chatMailMinAge that no earlier digest covered get at
// most one email per local day with the number of messages and the senders' names and a link to the chat – never
// message contents. Skipped: demo tenants, demo guests, disabled/deleted/opted-out accounts, accounts without a
// mailbox, users who turned the email off (user_settings.chat_mail), muted conversations and conversations with a
// member under 14 (those open only right after a duel, game.ChatWindowOpen – a later email would lead nowhere).

const chatMailMinAge = time.Hour

// RunChatMailDigest sends the due chat digests of one tenant (the job handler of jobs.KindChatMail).
func (s *Server) RunChatMailDigest(ctx context.Context, tenantID uuid.UUID) error {
	t, err := store.GetTenant(ctx, s.DB.Sys, tenantID)
	if err != nil {
		return err
	}
	return s.runChatMailDigest(ctx, t, time.Now())
}

type chatDigestOut struct {
	userID  uuid.UUID
	until   time.Time
	message mailer.Message
}

func (s *Server) runChatMailDigest(ctx context.Context, t store.Tenant, now time.Time) error {
	if t.Settings.Demo || !t.Open() || s.Mailer == nil || !s.Mailer.Configured() {
		return nil
	}
	local := now.In(t.Location())
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, t.Location())
	var out []chatDigestOut
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		cands, err := store.ChatMailCandidates(ctx, tx, now.Add(-chatMailMinAge), dayStart)
		if err != nil || len(cands) == 0 {
			return err
		}
		// conversations with a minor member are left out (see above)
		var convIDs []uuid.UUID
		seen := map[uuid.UUID]bool{}
		for _, c := range cands {
			for _, u := range c.Unread {
				if !seen[u.ConversationID] {
					seen[u.ConversationID] = true
					convIDs = append(convIDs, u.ConversationID)
				}
			}
		}
		closed := map[uuid.UUID]bool{}
		minors, err := game.Under14Set(ctx, tx, t)
		if err != nil {
			return err
		}
		if len(minors) > 0 {
			members, err := store.ChatMembersOf(ctx, tx, convIDs)
			if err != nil {
				return err
			}
			for conv, ms := range members {
				for _, m := range ms {
					closed[conv] = closed[conv] || minors[m]
				}
			}
		}
		var senderIDs []uuid.UUID
		for _, c := range cands {
			for _, u := range c.Unread {
				senderIDs = append(senderIDs, u.SenderID)
			}
		}
		users, err := store.ChatUsers(ctx, tx, senderIDs)
		if err != nil {
			return err
		}
		chatLink, settingsLink := s.tenantURL(t.Slug)+"/chat", s.tenantURL(t.Slug)+"/settings"
		for _, c := range cands {
			if !store.HasMailbox(c.Email) {
				continue
			}
			count := 0
			var until time.Time
			var names []string
			named := map[uuid.UUID]bool{}
			for _, u := range c.Unread { // most recent first
				if closed[u.ConversationID] {
					continue
				}
				count += u.Count
				if u.Latest.After(until) {
					until = u.Latest
				}
				if su, ok := users[u.SenderID]; ok && !named[u.SenderID] {
					named[u.SenderID] = true
					names = append(names, su.Name)
				}
			}
			if count == 0 {
				continue
			}
			lang := c.Locale
			if lang != "de" && lang != "en" {
				lang = "de"
				if t.Settings.QuestionLang() == "en" {
					lang = "en"
				}
			}
			out = append(out, chatDigestOut{userID: c.UserID, until: until, message: mailer.ChatDigest{Lang: lang, TenantName: t.Name,
				Count: count, Senders: names, Link: chatLink, SettingsLink: settingsLink}.Message(c.Email)})
		}
		return nil
	})
	if err != nil || len(out) == 0 {
		return err
	}
	sent := 0
	for _, d := range out {
		if err := s.Mailer.Send(ctx, d.message); err != nil {
			// SMTP trouble: stop here; the job retries and the users mailed so far are already marked
			slog.WarnContext(ctx, "chat digest mail failed", "tenant", t.ID, "user", d.userID, "err", err)
			return err
		}
		if err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			return store.MarkChatMailSent(ctx, tx, t.ID, d.userID, now, d.until)
		}); err != nil {
			return err
		}
		sent++
	}
	slog.InfoContext(ctx, "chat digest mails sent", "tenant", t.ID, "mails", sent)
	return nil
}
