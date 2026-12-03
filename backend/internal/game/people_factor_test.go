package game

import "testing"

func TestPeopleFactor(t *testing.T) {
	for n, want := range map[int]float64{10: 0.5, 25: 0.7, 50: 1, 100: 1.4, 200: 2, 400: 2.5, 0: 1} {
		if got := PeopleFactor(n); got != want {
			t.Errorf("%d persons: %v, want %v", n, got, want)
		}
	}
}
