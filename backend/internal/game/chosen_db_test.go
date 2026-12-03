package game_test

import "testing"

// Wrong answer naming a person → the result explains who that person is (department etc.); correct answers don't.
func TestWrongAnswerExplainsChosenPerson(t *testing.T) {
	env := newTrainerEnv(t, 12)
	user := env.users[0]
	seen := false
	for i := 0; i < 60 && !seen; i++ {
		q, err := env.eng.Next(env.ctx, env.tenant, user)
		if err != nil {
			t.Fatal(err)
		}
		correct := env.correctIndex(t, q.ID)
		wrong := (correct + 1) % len(q.Options)
		res, err := env.eng.Answer(env.ctx, env.tenant, user, q.ID, &wrong)
		if err != nil {
			t.Fatal(err)
		}
		if res.Chosen == nil {
			continue
		}
		seen = true
		if res.Chosen.Name == "" || res.Chosen.Department == "" || res.Chosen.UserID == nil {
			t.Fatalf("chosen card incomplete: %+v", res.Chosen)
		}
		if res.Reveal != nil && res.Reveal.UserID != nil && *res.Reveal.UserID == *res.Chosen.UserID {
			t.Fatal("chosen person must not be the correct one")
		}
	}
	if !seen {
		t.Fatal("no person question with a chosen card in 60 questions")
	}
	// correct answer: no chosen card
	q, err := env.eng.Next(env.ctx, env.tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	c := env.correctIndex(t, q.ID)
	if res, err := env.eng.Answer(env.ctx, env.tenant, user, q.ID, &c); err != nil || res.Chosen != nil {
		t.Fatalf("correct answer: chosen=%+v err=%v", res.Chosen, err)
	}
}
