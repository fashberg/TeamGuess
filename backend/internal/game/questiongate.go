package game

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Level thresholds: to keep playing you have to contribute own questions.
// Level 5 → 1 question, level 7 → 2, level 10 → 3, level 15 → 5; no further thresholds after that.
var QuestionGates = []struct{ Level, Questions int }{{5, 1}, {7, 2}, {10, 3}, {15, 5}}

// RequiredQuestions returns the number of own questions required for a level and the corresponding threshold (0 = none).
func RequiredQuestions(level int) (needed, gateLevel int) {
	for _, g := range QuestionGates {
		if level >= g.Level {
			needed, gateLevel = g.Questions, g.Level
		}
	}
	return needed, gateLevel
}

// NextGate: the next threshold not yet reached (0, 0 = none left).
func NextGate(level int) (gateLevel, needed int) {
	for _, g := range QuestionGates {
		if level < g.Level {
			return g.Level, g.Questions
		}
	}
	return 0, 0
}

// GateState describes whether the game is locked due to missing own questions.
type GateState struct {
	Locked    bool `json:"locked"`
	Needed    int  `json:"needed"`    // own questions required for the current level
	Have      int  `json:"have"`      // submitted own questions (excluding rejected ones)
	Level     int  `json:"level"`     // threshold currently in effect (0 = none)
	NextLevel int  `json:"nextLevel"` // next threshold (0 = none left)
	NextNeed  int  `json:"nextNeed"`
}

// QuestionsRequiredError: game locked until enough own questions are submitted.
type QuestionsRequiredError struct{ Gate GateState }

// MinPeopleToPlay: below this many people in the directory the team can't play yet (invite colleagues first).
const MinPeopleToPlay = 5

// TooFewPeopleError: the tenant's directory has fewer than MinPeopleToPlay people.
type TooFewPeopleError struct{ Have, Need int }

func (e TooFewPeopleError) Error() string {
	return fmt.Sprintf("only %d of %d people needed to play", e.Have, e.Need)
}

// PeopleCount: people in the directory (the pool questions are built from; guests and opted-out excluded).
func (e *Engine) PeopleCount(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (int, error) {
	dir, err := e.Directory(ctx, tx, tenantID)
	if err != nil {
		return 0, err
	}
	return len(dir.Users), nil
}

func (e QuestionsRequiredError) Error() string {
	return fmt.Sprintf("ab Level %d sind %d eigene Fragen nötig (vorhanden: %d)", e.Gate.Level, e.Gate.Needed, e.Gate.Have)
}

func gateFor(level, have int) GateState {
	needed, gl := RequiredQuestions(level)
	nl, nn := NextGate(level)
	return GateState{Locked: have < needed, Needed: needed, Have: have, Level: gl, NextLevel: nl, NextNeed: nn}
}

// QuestionGate checks the threshold for a person (within a tenant transaction).
func (e *Engine) QuestionGate(ctx context.Context, tx pgx.Tx, userID uuid.UUID, level int) (GateState, error) {
	have, err := store.OwnQuestionCount(ctx, tx, userID)
	if err != nil {
		return GateState{}, err
	}
	return gateFor(level, have), nil
}
