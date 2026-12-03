package game_test

import (
	"errors"
	"testing"

	"github.com/teamguess/backend/internal/game"
)

// A team with fewer than MinPeopleToPlay people can't play yet; from 5 on it can.
func TestTooFewPeopleBlocksPlay(t *testing.T) {
	small := newTrainerEnv(t, 4)
	_, err := small.eng.Next(small.ctx, small.tenant, small.users[0])
	var tf game.TooFewPeopleError
	if !errors.As(err, &tf) || tf.Have != 4 || tf.Need != game.MinPeopleToPlay {
		t.Fatalf("4 people: want TooFewPeopleError, got %v", err)
	}
	ok := newTrainerEnv(t, 5)
	if _, err := ok.eng.Next(ok.ctx, ok.tenant, ok.users[0]); errors.As(err, &tf) {
		t.Fatalf("5 people must be able to play: %v", err)
	}
}

func TestReferralPointsBoost(t *testing.T) {
	if game.ReferralPointsFor(1) != 2*game.ReferralPoints || game.ReferralPointsFor(10) != 2*game.ReferralPoints {
		t.Fatal("first 10 players: double points")
	}
	if game.ReferralPointsFor(11) != game.ReferralPoints {
		t.Fatal("from the 11th player: normal points")
	}
}
