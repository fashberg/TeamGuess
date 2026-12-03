package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

// Company skin packages (tenant_brands, see internal/brand). Platform access (super admin, public asset route).

// SetTenantBrand stores (replaces) the tenant's normalized brand package.
func SetTenantBrand(ctx context.Context, q Q, tenantID uuid.UUID, version string, manifest json.RawMessage, pkg []byte, by uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO tenant_brands (tenant_id, version, manifest, package, updated_by) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (tenant_id) DO UPDATE SET version = EXCLUDED.version, manifest = EXCLUDED.manifest, package = EXCLUDED.package,
		updated_at = now(), updated_by = EXCLUDED.updated_by`, tenantID, version, manifest, pkg, by)
	return err
}

// TenantBrandPackage returns the stored archive and its version (ErrNotFound = no package).
func TenantBrandPackage(ctx context.Context, q Q, tenantID uuid.UUID) (version string, pkg []byte, err error) {
	err = q.QueryRow(ctx, `SELECT version, package FROM tenant_brands WHERE tenant_id = $1`, tenantID).Scan(&version, &pkg)
	return version, pkg, notFound(err)
}

// DeleteTenantBrand removes the package; reports whether one existed.
func DeleteTenantBrand(ctx context.Context, q Q, tenantID uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `DELETE FROM tenant_brands WHERE tenant_id = $1`, tenantID)
	return tag.RowsAffected() > 0, err
}
