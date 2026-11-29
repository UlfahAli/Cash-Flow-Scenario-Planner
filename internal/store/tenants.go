package store

import (
	"context"
	"time"
)

type Tenant struct {
	ID ID `db:"id"`

	Name      string     `db:"name"`
	ExpiresAt *time.Time `db:"expires_at"`
}

func (r *Repository) CreateTenant(ctx context.Context, tenantID ID, value Tenant) error {
	return execute(ctx, r.db, tenantID,
		"INSERT INTO tenants (id, name, expires_at) VALUES ($1, $2, $3)", value.Name, value.ExpiresAt)
}

func (r *Repository) GetTenant(ctx context.Context, tenantID ID) (Tenant, error) {
	return get[Tenant](ctx, r.db, tenantID,
		"SELECT id, name, expires_at FROM tenants WHERE id = $1")
}

func (r *Repository) UpdateTenant(ctx context.Context, tenantID ID, value Tenant) error {
	return execute(ctx, r.db, tenantID,
		"UPDATE tenants SET name = $2, expires_at = $3 WHERE id = $1", value.Name, value.ExpiresAt)
}

func (r *Repository) DeleteTenant(ctx context.Context, tenantID ID) error {
	return execute(ctx, r.db, tenantID, "DELETE FROM tenants WHERE id = $1")
}
