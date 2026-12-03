package seed

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

func TestParseDemoTenants(t *testing.T) {
	// "office"/"simpsons": datasets removed in 2026-12 – older installations may still list them (skipped, no crash)
	got := ParseDemoTenants(" demo:company, familydemo:family ,bad:xyz,,solo, hillcrest:company:Paper ,pickleton:family:toon," +
		"wrong:family:paper,nope:company:toon,odd:company:unknown,old1:company:office,old2:family:simpsons")
	want := []DemoTenantSpec{{"demo", "company", ""}, {"familydemo", "family", ""}, {"solo", "company", ""},
		{"hillcrest", "company", DatasetPaper}, {"pickleton", "family", DatasetToon}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: %+v want %+v", i, got[i], want[i])
		}
	}
}

// Both demo tenants are created with demo data; a second run changes nothing.
func TestEnsureDemoTenants(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(d.Close) // registered first → runs after the tenant cleanup below (defer would close it too early)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := storage.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sfx := uuid.NewString()[:6]
	specs := []DemoTenantSpec{{"dc-" + sfx, store.EditionCompany, ""}, {"df-" + sfx, store.EditionFamily, ""}}
	t.Cleanup(func() {
		for _, sp := range specs {
			if _, err := d.Sys.Exec(ctx, `DELETE FROM tenants WHERE slug=$1`, sp.Slug); err != nil {
				t.Errorf("cleanup %s: %v", sp.Slug, err)
			}
		}
	})
	counts := func() []int {
		var out []int
		for _, sp := range specs {
			tn, err := store.GetTenantBySlug(ctx, d.Sys, sp.Slug)
			if err != nil {
				t.Fatal(err)
			}
			if !tn.Settings.Demo || tn.Edition != sp.Edition || !tn.Open() {
				t.Fatalf("tenant %s: demo=%v edition=%s status=%s", sp.Slug, tn.Settings.Demo, tn.Edition, tn.Status)
			}
			u, err := store.CountPlanUsage(ctx, d.Sys, tn.ID)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, u.Objects)
		}
		return out
	}
	if err := EnsureDemoTenants(ctx, d, st, specs); err != nil {
		t.Fatal(err)
	}
	first := counts()
	if first[0] < 50 || first[1] < 30 {
		t.Fatalf("demo data missing: %v", first)
	}
	if err := EnsureDemoTenants(ctx, d, st, specs); err != nil {
		t.Fatal(err)
	}
	if again := counts(); again[0] != first[0] || again[1] != first[1] {
		t.Fatalf("second run changed data: %v → %v", first, again)
	}
}
