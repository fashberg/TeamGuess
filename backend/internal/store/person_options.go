package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Family persons as answer options of stored questions ----
//
// In family tenants every person answer of a stored question (own questions and family questions) is an option
// {kind: "person", ref: family_persons.id} – persons without login (children, deceased, not invited) included.
// Older family questions stored {kind: "user", ref: users.id | family_persons.id}; they are converted by
// game.ConvertFamilyPersonOptions. Company tenants keep {kind: "user", ref: users.id}.

// Option kinds referring to people.
const (
	OptionSelf   = "self"   // own question: the creator (no ref)
	OptionUser   = "user"   // company tenants: users.id (legacy in family tenants)
	OptionPerson = "person" // family tenants: family_persons.id
	OptionRandom = "random" // drawn when served
)

// PersonRef: the person an option refers to (kind user or person with a ref).
func (o Option) PersonRef() (uuid.UUID, bool) {
	if (o.Kind == OptionUser || o.Kind == OptionPerson) && o.Ref != nil {
		return *o.Ref, true
	}
	return uuid.Nil, false
}

// QuestionOptionsRow: id, status and options of a stored question (conversion/purge rewrites).
type QuestionOptionsRow struct {
	ID      uuid.UUID `db:"id"`
	Status  string    `db:"status"`
	Options []Option  `db:"options"`
}

// QuestionsWithOptionKind: the tenant's questions (any category/status) with at least one option of kind, locked
// for update until the end of the transaction (a concurrent edit waits instead of being overwritten).
func QuestionsWithOptionKind(ctx context.Context, q Q, kind string) ([]QuestionOptionsRow, error) {
	pat, _ := json.Marshal([]map[string]string{{"kind": kind}})
	rows, _ := q.Query(ctx, `SELECT id, status, options FROM questions WHERE options @> $1::jsonb ORDER BY created_at, id
		FOR UPDATE`, string(pat))
	return pgx.CollectRows(rows, pgx.RowToStructByName[QuestionOptionsRow])
}

// questionsWithRef: the tenant's questions with an option referring to ref (any kind).
func questionsWithRef(ctx context.Context, q Q, ref uuid.UUID) ([]QuestionOptionsRow, error) {
	pat, _ := json.Marshal([]map[string]string{{"ref": ref.String()}})
	rows, _ := q.Query(ctx, `SELECT id, status, options FROM questions WHERE options @> $1::jsonb ORDER BY created_at, id
		FOR UPDATE`, string(pat))
	return pgx.CollectRows(rows, pgx.RowToStructByName[QuestionOptionsRow])
}

// SetQuestionOptions replaces the stored options only (status, texts and stats stay).
func SetQuestionOptions(ctx context.Context, q Q, id uuid.UUID, opts []Option) error {
	_, err := q.Exec(ctx, `UPDATE questions SET options=$2 WHERE id=$1`, id, opts)
	return err
}

// FamilyPersonIDs: all person ids of the tenant (incl. pets and soft-deleted) and the live person linked to each
// login (users.id → family_persons.id).
func FamilyPersonIDs(ctx context.Context, q Q) (map[uuid.UUID]bool, map[uuid.UUID]uuid.UUID, error) {
	rows, _ := q.Query(ctx, `SELECT id, user_id, deleted_at IS NULL FROM family_persons`)
	persons, byUser := map[uuid.UUID]bool{}, map[uuid.UUID]uuid.UUID{}
	var id uuid.UUID
	var user *uuid.UUID
	var live bool
	_, err := pgx.ForEachRow(rows, []any{&id, &user, &live}, func() error {
		persons[id] = true
		if user != nil && live {
			byUser[*user] = id
		}
		return nil
	})
	return persons, byUser, err
}

// PersonOptionReason: status reason of a question deactivated because the person of its correct answer was deleted.
const PersonOptionReason = "person_deleted"

// RewritePersonOptions: the person `from` is going away (purge, or merge into `to`). Every question option referring
// to it (kind user/person) is rewritten:
//   - merge (to != nil): it refers to `to` (kind person); a wrong answer that now duplicates another answer of
//     the question becomes random;
//   - purge (to == nil): a wrong answer becomes random (the question stays playable); the correct answer of a
//     family question loses its ref and the question is deactivated (reason person_deleted) – it was about the
//     person and is unplayable without them (own questions always have "self" as the correct answer).
//
// Returns the number of rewritten questions.
func RewritePersonOptions(ctx context.Context, q Q, from uuid.UUID, to *uuid.UUID) (int, error) {
	list, err := questionsWithRef(ctx, q, from)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, row := range list {
		opts := make([]Option, len(row.Options))
		copy(opts, row.Options)
		deactivate := false
		changed := false
		for i, o := range opts {
			ref, ok := o.PersonRef()
			if !ok || ref != from {
				continue
			}
			changed = true
			switch {
			case to != nil:
				id := *to
				opts[i] = Option{Kind: OptionPerson, Ref: &id}
			case i == 0:
				opts[i] = Option{Kind: OptionPerson}
				deactivate = true
			default:
				opts[i] = Option{Kind: OptionRandom}
			}
		}
		if !changed {
			continue
		}
		if to != nil { // the merged person may now appear twice: keep the first occurrence
			seen := map[uuid.UUID]bool{}
			for i, o := range opts {
				if ref, ok := o.PersonRef(); ok {
					if seen[ref] && i > 0 {
						opts[i] = Option{Kind: OptionRandom}
					}
					seen[ref] = true
				}
			}
		}
		if err := SetQuestionOptions(ctx, q, row.ID, opts); err != nil {
			return n, err
		}
		if deactivate && (row.Status == "pending" || row.Status == "review" || row.Status == "active") {
			if _, err := q.Exec(ctx, `UPDATE questions SET status='deactivated', status_reason=$2, deactivated_at=now()
				WHERE id=$1`, row.ID, PersonOptionReason); err != nil {
				return n, err
			}
		}
		n++
	}
	if to != nil { // "about someone else" questions follow the merged person (purge: the FK sets NULL on delete)
		if _, err := q.Exec(ctx, `UPDATE questions SET subject_person_id=$2 WHERE subject_person_id=$1`, from, *to); err != nil {
			return n, err
		}
	} else { // purge: a question about the person with text answers (mode 2) is unplayable without them
		tag, err := q.Exec(ctx, `UPDATE questions SET status='deactivated', status_reason=$2, deactivated_at=now()
			WHERE subject_person_id=$1 AND target='freetext' AND status IN ('pending','review','active')`, from, PersonOptionReason)
		if err != nil {
			return n, err
		}
		n += int(tag.RowsAffected())
	}
	return n, nil
}
