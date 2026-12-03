package game

import "math"

// Points factor of the family edition: more persons in play make questions harder and pay more.
// factor = √(persons / PeopleFactorBase), between PeopleFactorMin and PeopleFactorMax, rounded to 0.1
// (25 → ×0.7, 50 → ×1, 100 → ×1.4, 200 → ×2, 313+ → ×2.5). Applies to the answer points (base + speed) only.
const (
	PeopleFactorBase = 50
	PeopleFactorMin  = 0.5
	PeopleFactorMax  = 2.5
)

// PeopleFactor: the multiplier for n persons in play.
func PeopleFactor(n int) float64 {
	if n <= 0 {
		return 1
	}
	f := math.Sqrt(float64(n) / PeopleFactorBase)
	return math.Round(min(PeopleFactorMax, max(PeopleFactorMin, f))*10) / 10
}
