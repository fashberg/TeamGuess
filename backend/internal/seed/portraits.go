package seed

import (
	"embed"
	"encoding/json"
	"math/rand/v2"
	"sort"
	"sync"
)

// Demo portraits: AI-generated photos of fictional adults (no real persons), embedded in the binary – see
// portraits/README.md for origin and license and portraits/manifest.json for the approximate age of each face.
//
//go:embed portraits/f/*.jpg portraits/m/*.jpg portraits/manifest.json
var portraitFS embed.FS

// portrait: one manifest entry (File relative to portraits/, Gender "f" | "m", Age = approximate apparent age).
type portrait struct {
	File   string `json:"file"`
	Gender string `json:"gender"`
	Age    int    `json:"age"`
	Bucket string `json:"bucket"`
	Prompt string `json:"prompt"`
}

var (
	portraitsOnce sync.Once
	portraitList  []portrait
)

func loadPortraits() []portrait {
	portraitsOnce.Do(func() {
		raw, err := portraitFS.ReadFile("portraits/manifest.json")
		if err != nil {
			return
		}
		_ = json.Unmarshal(raw, &portraitList)
		sort.Slice(portraitList, func(i, j int) bool { return portraitList[i].File < portraitList[j].File })
	})
	return portraitList
}

// portraitPicker hands out every embedded portrait at most once (unique faces within one tenant), preferring the
// face whose apparent age is closest to the wanted age.
type portraitPicker struct {
	rng  *rand.Rand
	used map[string]bool
}

func newPortraitPicker(rng *rand.Rand) *portraitPicker {
	return &portraitPicker{rng: rng, used: map[string]bool{}}
}

// pick returns the JPEG of an unused portrait of the gender closest to age (age <= 0: any age); ok=false when the
// gender's pool is exhausted. Ties are broken randomly (deterministic for a seeded rng).
func (pp *portraitPicker) pick(female bool, age int) ([]byte, bool) {
	g := "m"
	if female {
		g = "f"
	}
	best, bestScore := -1, 0.0
	for i, p := range loadPortraits() {
		if p.Gender != g || pp.used[p.File] {
			continue
		}
		score := pp.rng.Float64() * 4 // jitter: similar ages get mixed
		if age > 0 {
			d := float64(p.Age - age)
			if d < 0 {
				d = -d
			}
			score += d
		}
		if best < 0 || score < bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil, false
	}
	p := loadPortraits()[best]
	data, err := portraitFS.ReadFile("portraits/" + p.File)
	if err != nil {
		return nil, false
	}
	pp.used[p.File] = true
	return data, true
}
