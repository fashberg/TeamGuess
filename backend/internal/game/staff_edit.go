package game

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// OptionalString: a JSON field that distinguishes "absent" (Set=false: keep), null (Set, Value nil: remove) and a value.
type OptionalString struct {
	Set   bool
	Value *string
}

func (o *OptionalString) UnmarshalJSON(b []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	o.Value = &s
	return nil
}

// StaffEditInput: staff correct a player's own question in place (both languages at once) with the player's editor.
// The category, target and subject stay; status, stats and the creator's credit are untouched (no new AI moderation).
type StaffEditInput struct {
	TextDe string `json:"textDe"`
	TextEn string `json:"textEn"`
	// Answers: free-text questions (general, "about someone else" mode 2) – all options in stored order, index 0 = correct
	Answers []struct {
		De string `json:"de"`
		En string `json:"en"`
	} `json:"answers"`
	// Distractors: person/department questions – the three wrong answers (random or a picked person/department)
	Distractors []Distractor `json:"distractors"`
	// ImageKey: the question image (absent = keep, null = remove, else an upload key of this tenant)
	ImageKey OptionalString `json:"imageKey"`
}

// StaffUpdateQuestion applies a staff edit to an own question (not company questions: they have their own editor).
// Picked persons are checked against the creator's view, like when the creator edits the question.
func (e *Engine) StaffUpdateQuestion(ctx context.Context, tenantID, id uuid.UUID, in StaffEditInput) error {
	de, en := strings.TrimSpace(in.TextDe), strings.TrimSpace(in.TextEn)
	if in.ImageKey.Value != nil && !strings.HasPrefix(*in.ImageKey.Value, tenantID.String()+"/uploads/") {
		return ValidationError{"image"}
	}
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err := store.GetQuestion(ctx, tx, id)
		if err != nil {
			return err
		}
		if q.Category == "company" {
			return ValidationError{"category"}
		}
		src, other := de, en
		if q.SourceLang == "en" {
			src, other = en, de
		}
		if n := utf8.RuneCountInString(src); n < 8 || n > 300 {
			return ValidationError{"text_length"}
		}
		if utf8.RuneCountInString(other) > 300 {
			return ValidationError{"text_length"}
		}
		opts := append([]store.Option(nil), q.Options...)
		switch {
		case q.Target == "freetext":
			if opts, err = staffTextOptions(q, in); err != nil {
				return err
			}
		case (q.Target == "person" || q.Target == "department") && in.Distractors != nil:
			dir, err := e.viewerDirByID(ctx, tx, tenantID, q.CreatorID)
			if err != nil {
				return err
			}
			if opts, err = staffPersonOptions(dir, q, in.Distractors); err != nil {
				return err
			}
		}
		image := q.ImageKey
		if in.ImageKey.Set {
			image = in.ImageKey.Value
		}
		_, err = tx.Exec(ctx, `UPDATE questions SET text_de=$2, text_en=$3, options=$4, image_key=$5, updated_at=now() WHERE id=$1`,
			id, nilIfEmpty(de), nilIfEmpty(en), opts, image)
		return err
	})
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// staffTextOptions: free-text answers in both languages; the source language is required, the other one optional.
func staffTextOptions(q store.Question, in StaffEditInput) ([]store.Option, error) {
	if len(in.Answers) != len(q.Options) {
		return nil, ValidationError{"answers"}
	}
	seen := map[string]bool{}
	opts := make([]store.Option, 0, len(in.Answers))
	for _, a := range in.Answers {
		o := store.Option{Kind: "text", De: strings.TrimSpace(a.De), En: strings.TrimSpace(a.En)}
		src := o.De
		if q.SourceLang == "en" {
			src = o.En
		}
		if n := utf8.RuneCountInString(src); n < 1 || n > 80 || utf8.RuneCountInString(o.De) > 80 || utf8.RuneCountInString(o.En) > 80 {
			return nil, ValidationError{"answer_length"}
		}
		if seen[strings.ToLower(src)] {
			return nil, ValidationError{"duplicate_option"}
		}
		seen[strings.ToLower(src)] = true
		opts = append(opts, o)
	}
	return opts, nil
}

// staffPersonOptions: the correct answer (creator, subject or the creator's department) stays, the three wrong answers
// (persons or departments) are replaced.
func staffPersonOptions(dir *Directory, q store.Question, ds []Distractor) ([]store.Option, error) {
	if len(ds) != 3 || len(q.Options) == 0 {
		return nil, ValidationError{"distractors"}
	}
	used := map[uuid.UUID]bool{q.CreatorID: true}
	if self := dir.Get(q.CreatorID); self != nil {
		used[self.ID] = true                                      // family: the creator's person
		if q.Target == "department" && self.DepartmentID != nil { // own departments would also be correct
			used[*self.DepartmentID] = true
			for _, id := range self.ExtraDeptIDs {
				used[id] = true
			}
		}
	}
	if q.Options[0].Ref != nil {
		used[*q.Options[0].Ref] = true
	}
	opts := []store.Option{q.Options[0]}
	for _, d := range ds {
		if d.Mode != "pick" || d.Ref == nil {
			opts = append(opts, store.Option{Kind: "random"})
			continue
		}
		if used[*d.Ref] {
			return nil, ValidationError{"duplicate_option"}
		}
		used[*d.Ref] = true
		if q.Target == "department" {
			if _, ok := dir.DeptName(*d.Ref); !ok {
				return nil, ValidationError{"unknown_department"}
			}
			opts = append(opts, store.Option{Kind: "department", Ref: d.Ref})
			continue
		}
		if dir.IsFamily() {
			if dir.familyAnswerPerson(*d.Ref) == nil {
				return nil, ValidationError{"unknown_user"}
			}
			opts = append(opts, store.Option{Kind: store.OptionPerson, Ref: d.Ref})
			continue
		}
		if dir.Get(*d.Ref) == nil {
			return nil, ValidationError{"unknown_user"}
		}
		opts = append(opts, store.Option{Kind: store.OptionUser, Ref: d.Ref})
	}
	return opts, nil
}

// StaffDeleteQuestion soft-deletes a question of the moderation list (restore: StaffRestoreQuestion; purged after
// store.DeletedRetention by the daily job).
func (e *Engine) StaffDeleteQuestion(ctx context.Context, tenantID, id uuid.UUID) error {
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.SoftDeleteQuestion(ctx, tx, id) })
}

// StaffRestoreQuestion brings a soft-deleted question back as deactivated (converted ones as converted).
func (e *Engine) StaffRestoreQuestion(ctx context.Context, tenantID, id uuid.UUID) error {
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.RestoreQuestion(ctx, tx, id) })
}
