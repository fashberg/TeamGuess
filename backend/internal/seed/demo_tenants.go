package seed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// DemoTenantSpec: one entry of DEMO_TENANTS ("slug:edition[:dataset]", e.g.
// "demo:company,familydemo:family,hillcrest:company:paper,pickleton:family:toon").
// Dataset "" = the default demo data of the edition (company: fictional colleagues, family: the Brandt family).
type DemoTenantSpec struct{ Slug, Edition, Dataset string }

// demo datasets (third field of a DEMO_TENANTS entry)
const (
	DatasetPaper = "paper" // company: Hillcrest Paper Co., a small paper wholesaler in Millbrook (illustrated avatars)
	DatasetToon  = "toon"  // family: the Pickletons of Puddington with neighbours, friends and bosses (illustrated avatars)
)

// datasetEdition: the edition a dataset requires.
var datasetEdition = map[string]string{DatasetPaper: store.EditionCompany, DatasetToon: store.EditionFamily}

// ParseDemoTenants parses DEMO_TENANTS; invalid entries (unknown edition, unknown dataset – e.g. the removed
// "office"/"simpsons" datasets of older installations – or a dataset of the other edition) are skipped with a
// warning, never fatal.
func ParseDemoTenants(s string) []DemoTenantSpec {
	var out []DemoTenantSpec
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		slug, rest, _ := strings.Cut(part, ":")
		edition, dataset, _ := strings.Cut(rest, ":")
		slug, edition = strings.ToLower(strings.TrimSpace(slug)), strings.ToLower(strings.TrimSpace(edition))
		dataset = strings.ToLower(strings.TrimSpace(dataset))
		if edition == "" {
			edition = store.EditionCompany
		}
		if slug == "" || (edition != store.EditionCompany && edition != store.EditionFamily) ||
			(dataset != "" && datasetEdition[dataset] != edition) {
			slog.Warn("DEMO_TENANTS: invalid entry ignored", "entry", part)
			continue
		}
		out = append(out, DemoTenantSpec{Slug: slug, Edition: edition, Dataset: dataset})
	}
	return out
}

// EnsureDemoTenants creates missing demo tenants (demo switch on, "Enter demo" login, unlimited plan) and
// generates their demo data once (company: fictional colleagues or the Hillcrest dataset, family: the demo family
// or the Pickleton dataset). Existing tenants are left alone except that missing demo data is generated – idempotent, runs on every API start.
func EnsureDemoTenants(ctx context.Context, d *db.DB, st storage.Store, specs []DemoTenantSpec) error {
	var errs []error
	for _, sp := range specs {
		if err := ensureDemoTenant(ctx, d, st, sp); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sp.Slug, err))
		}
	}
	return errors.Join(errs...)
}

func ensureDemoTenant(ctx context.Context, d *db.DB, st storage.Store, sp DemoTenantSpec) error {
	t, err := store.GetTenantBySlug(ctx, d.Sys, sp.Slug)
	if errors.Is(err, store.ErrNotFound) {
		in := store.TenantInput{Slug: sp.Slug, Edition: sp.Edition, Plan: "unlimited",
			Settings: store.TenantSettings{Timezone: "Europe/Berlin", AuthMode: store.AuthManual, Demo: true}}
		switch {
		case sp.Dataset == DatasetPaper:
			in.Name, in.Status = "Hillcrest Paper Co. (Demo)", store.TenantActive
		case sp.Dataset == DatasetToon:
			in.Name, in.Status = "Familie Pickleton aus Puddington (Demo)", store.TenantInvite
		case sp.Edition == store.EditionFamily:
			in.Name, in.Status = "Familie Brandt (Demo)", store.TenantInvite // family tenants: no "open" status
		default:
			in.Name, in.Status = "ACME Demo GmbH", store.TenantActive
		}
		if t, err = store.CreateTenant(ctx, d.Sys, in, nil); err != nil {
			return err
		}
		slog.Info("audit: tenant created", "tenant", t.ID, "edition", sp.Edition, "demo", true, "critical", true)
	} else if err != nil {
		return err
	}
	if !t.Settings.Demo || t.Edition != sp.Edition {
		slog.Warn("DEMO_TENANTS: existing tenant is not a matching demo tenant – left alone", "slug", sp.Slug)
		return nil
	}
	// demo data only once (an empty directory = never generated)
	n, err := store.CountPlanUsage(ctx, d.Sys, t.ID)
	if err != nil {
		return err
	}
	if n.Objects > 0 {
		return nil
	}
	created, err := GenerateDemoDataset(ctx, d, st, t, sp.Dataset)
	if err == nil {
		slog.Info("demo data generated", "slug", sp.Slug, "dataset", sp.Dataset, "count", created)
	}
	return err
}

// GenerateDemoDataset generates a demo tenant's dataset ("" = the edition's default: fictional colleagues or the
// Brandt family; DatasetPaper, DatasetToon) – the same data EnsureDemoTenants creates on first start.
func GenerateDemoDataset(ctx context.Context, d *db.DB, st storage.Store, t store.Tenant, dataset string) (int, error) {
	switch {
	case dataset == DatasetPaper && !t.IsFamily():
		return GeneratePaperDemo(ctx, d, st, t)
	case dataset == DatasetToon && t.IsFamily():
		return GenerateToonDemo(ctx, d, st, t)
	case t.IsFamily():
		return GenerateDemoFamily(ctx, d, st, t)
	default:
		return GenerateDemoDirectory(ctx, d, st, t, DemoDirectorySize)
	}
}

// DemoDatasetOf: the dataset of a demo tenant according to DEMO_TENANTS ("" = the edition's default, also for
// demo tenants that are not listed there).
func DemoDatasetOf(specs []DemoTenantSpec, slug string) string {
	for _, sp := range specs {
		if sp.Slug == slug {
			return sp.Dataset
		}
	}
	return ""
}
