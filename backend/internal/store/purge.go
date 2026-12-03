package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Privacy: delete a person's game data ----
//
// PurgeGameData deletes all personal game data of a person (idempotent, in the caller's transaction):
//
//   - question_instances (own answers/served questions), points_ledger, player_stats (points incl. the kids score, level,
//     streaks, credits, daily bonus), player_knowledge (own learning progress AND others' learning progress about
//     this person – they no longer appear in any question), referral_codes, player_flags (bot detection), question_reports (as reporter, incl. their report_messages threads),
//     report_messages authored by the person (also staff replies to other reporters), question_messages (moderation
//     threads of the person's questions and suggestions and messages authored by the person) and referrals (both as invitee and as
//     inviter – the points already credited to the other person stay in their points_ledger), photo_traits, photo_colors
//     (Gesichts-Match traits of the person's photo, also of the linked family record),
//
//   - easter_egg_wins (daily claims of the hidden org chart bonus incl. the board meeting bonus),
//
//   - live duels: duel_queue entry, duels the person played (cascading to duel_answers of both players), duel_results,
//
//   - oauth_grants (connected AI assistants of the MCP server incl. their tokens),
//
//   - push_subscriptions (Web Push devices for chat notifications) and chat_mail_digests (daily chat email state),
//
//   - own questions and family "about someone else" questions about the person are deactivated (not deleted – admin
//     history), suggested company questions stay
//     (they belong to the company), only the suggested_by attribution is removed.
//
//   - group chat memberships (the person leaves all groups – LeaveChatGroups: a group without moderator gets its
//     longest member as moderator, empty groups are deleted; the group pictures of deleted groups are removed by the
//     daily uploads cleanup). The person's messages stay until the account is deleted.
//
// Untouched: the users row (directory data), user_settings, credentials (local_credentials, invitations), 1:1 chats
// (private communication, not game data – deleted with the account: chat_* FKs cascade on DELETE FROM users),
// aggregated stats without personal reference to the playing person (autogen_stats, question stats) and the
// answers of other players to questions about this person.
// Family edition: the family_persons record and relations stay (they are other members' family facts; the
// caller sets family_persons.excluded), family_contributions fingerprints stay (anti-abuse: the same fact is
// never rewarded twice). Person-level deletion: PurgeFamilyPerson (family.go).
// The caller must clean up the Redis leaderboards after the commit (leaderboard.Board.Remove/Reset).
func PurgeGameData(ctx context.Context, q Q, userID uuid.UUID) (int64, error) {
	var total int64
	for _, sql := range []string{
		`DELETE FROM question_instances WHERE user_id=$1`,
		`DELETE FROM question_seen WHERE user_id=$1`,
		`DELETE FROM question_of_day_personal WHERE user_id=$1`, // personal question of the day (visibility filter / replacement)
		`DELETE FROM points_ledger WHERE user_id=$1`,
		`DELETE FROM player_stats WHERE user_id=$1`,
		`DELETE FROM easter_egg_wins WHERE user_id=$1`, // hidden org chart bonus (daily claim)
		// live duels: waiting list entry and all duels the person took part in (incl. both players' answers – the
		// points already credited to the opponent stay in their points_ledger)
		`DELETE FROM duel_queue WHERE user_id=$1`,
		`DELETE FROM duels WHERE player_a=$1 OR player_b=$1`,
		`DELETE FROM duel_results WHERE player_a=$1 OR player_b=$1`, // 1:1 leaderboard
		`DELETE FROM player_knowledge WHERE user_id=$1 OR subject_id=$1`,
		// family edition: others' learning progress about the person's family record
		`DELETE FROM player_knowledge WHERE subject_id IN (SELECT id FROM family_persons WHERE user_id=$1)`,
		// Gesichts-Match: traits derived from the person's photo (own and of the linked family record)
		`DELETE FROM photo_traits WHERE subject_id=$1`,
		`DELETE FROM photo_traits WHERE subject_id IN (SELECT id FROM family_persons WHERE user_id=$1)`,
		`DELETE FROM photo_colors WHERE subject_id=$1`,
		`DELETE FROM photo_colors WHERE subject_id IN (SELECT id FROM family_persons WHERE user_id=$1)`,
		`DELETE FROM referrals WHERE invitee_id=$1 OR inviter_id=$1`,
		`DELETE FROM referral_codes WHERE user_id=$1`,
		`DELETE FROM player_flags WHERE user_id=$1`,
		`DELETE FROM oauth_grants WHERE user_id=$1`,       // connected AI assistants (MCP): opted out = no more access
		`DELETE FROM push_subscriptions WHERE user_id=$1`, // chat Web Push devices (migration 00082): no more notifications
		`DELETE FROM chat_mail_digests WHERE user_id=$1`,  // daily chat email bookkeeping
		`DELETE FROM report_messages WHERE author_id=$1`,  // own messages in report conversations (also as staff)
		// moderation messages: the threads of the person's questions and own messages (also as staff)
		`DELETE FROM question_messages WHERE author_id=$1 OR question_id IN (SELECT id FROM questions WHERE creator_id=$1 OR suggested_by=$1)`,
		`DELETE FROM question_reports WHERE reporter_id=$1`, // cascades to the conversations with the reporter
		`UPDATE questions SET suggested_by=NULL WHERE suggested_by=$1`,
		`UPDATE questions SET opt_out_prev_status=status, status='deactivated', status_reason='opt_out', deactivated_at=now()
			WHERE creator_id=$1 AND status IN ('pending','review','active')`,
		// family "about someone else": questions about the person are deactivated (reason subject_opted_out; restored on opt-in
		// when neither side is opted out any more); the person's rejection reasons are removed
		`UPDATE questions SET opt_out_prev_status=status, status='deactivated', status_reason='subject_opted_out', deactivated_at=now()
			WHERE subject_person_id IN (SELECT id FROM family_persons WHERE user_id=$1) AND status IN ('pending','review','active')`,
		`UPDATE questions SET subject_reason=NULL WHERE subject_reason IS NOT NULL
			AND subject_person_id IN (SELECT id FROM family_persons WHERE user_id=$1)`,
	} {
		tag, err := q.Exec(ctx, sql, userID)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
	}
	if _, err := LeaveChatGroups(ctx, q, userID); err != nil {
		return total, err
	}
	return total, nil
}

// RestoreOptOutQuestions: opt-in – questions deactivated due to opt-out get their previous status back: own
// questions and family "about someone else" questions about the person – only if neither the creator nor the
// subject (person excluded, or its login opted out by the user or an admin) is still opted out. Game data stays deleted.
func RestoreOptOutQuestions(ctx context.Context, q Q, userID uuid.UUID) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE questions x SET status=coalesce(x.opt_out_prev_status, 'active'), status_reason=NULL,
			deactivated_at=NULL, opt_out_prev_status=NULL,
			activated_at = CASE WHEN coalesce(x.opt_out_prev_status, 'active')='active' THEN coalesce(x.activated_at, now()) ELSE x.activated_at END
		WHERE x.status='deactivated' AND x.status_reason IN ('opt_out', 'subject_opted_out')
			AND (x.creator_id=$1 OR x.subject_person_id IN (SELECT id FROM family_persons WHERE user_id=$1))
			AND EXISTS (SELECT 1 FROM users u WHERE u.id=x.creator_id AND NOT u.user_opt_out AND NOT u.admin_opt_out)
			AND NOT EXISTS (SELECT 1 FROM family_persons sp LEFT JOIN users su ON su.id=sp.user_id
				WHERE sp.id=x.subject_person_id AND (sp.excluded OR coalesce(su.user_opt_out OR su.admin_opt_out, false)))`, userID)
	return tag.RowsAffected(), err
}

// DeleteKnowledge: learning trainer turned off → delete the person's learning progress.
func DeleteKnowledge(ctx context.Context, q Q, userID uuid.UUID) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM player_knowledge WHERE user_id=$1`, userID)
	return tag.RowsAffected(), err
}

// DeleteTenantKnowledge: learning trainer disabled for the tenant → delete all learning trainer data of the tenant.
func DeleteTenantKnowledge(ctx context.Context, q Q, tenantID uuid.UUID) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM player_knowledge WHERE tenant_id=$1`, tenantID)
	return tag.RowsAffected(), err
}

// PurgeCandidates: people of a tenant whose game data must be deleted and still exists:
//   - deactivated accounts (no longer in import/sync), last active before cutoff. "Last active" =
//     last_active_at (written on every authenticated request at most every 5 minutes, so also
//     on login), otherwise first_login_at, otherwise created_at;
//   - opted-out accounts (self or by admin), e.g. set via sync override (safety net – the
//     API paths delete immediately).
func PurgeCandidates(ctx context.Context, q Q, cutoff time.Time) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT u.id FROM users u
		WHERE ((NOT u.account_enabled AND coalesce(u.last_active_at, u.first_login_at, u.created_at) < $1)
			OR u.user_opt_out OR u.admin_opt_out)
		AND (EXISTS (SELECT 1 FROM player_stats s WHERE s.user_id = u.id)
			OR EXISTS (SELECT 1 FROM question_instances i WHERE i.user_id = u.id)
			OR EXISTS (SELECT 1 FROM question_seen s WHERE s.user_id = u.id)
			OR EXISTS (SELECT 1 FROM points_ledger l WHERE l.user_id = u.id)
			OR EXISTS (SELECT 1 FROM player_knowledge k WHERE k.user_id = u.id OR k.subject_id = u.id)
			OR EXISTS (SELECT 1 FROM referrals r WHERE r.invitee_id = u.id OR r.inviter_id = u.id)
			OR EXISTS (SELECT 1 FROM referral_codes c WHERE c.user_id = u.id)
			OR EXISTS (SELECT 1 FROM question_reports r WHERE r.reporter_id = u.id)
			OR EXISTS (SELECT 1 FROM report_messages m WHERE m.author_id = u.id)
			OR EXISTS (SELECT 1 FROM question_messages m WHERE m.author_id = u.id)
			OR EXISTS (SELECT 1 FROM duels d WHERE d.player_a = u.id OR d.player_b = u.id)
			OR EXISTS (SELECT 1 FROM duel_results d WHERE d.player_a = u.id OR d.player_b = u.id)
			OR EXISTS (SELECT 1 FROM chat_members cm JOIN chat_conversations cc ON cc.id = cm.conversation_id
				WHERE cm.user_id = u.id AND cc.kind = 'group'))`, cutoff)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}
