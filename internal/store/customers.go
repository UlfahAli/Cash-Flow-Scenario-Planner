package store

import (
	"context"
)

type Customer struct {
	ID        ID     `db:"id"`
	TenantID  ID     `db:"tenant_id"`
	CompanyID ID     `db:"company_id"`
	Name      string `db:"name"`
}

func (r *Repository) CreateCustomer(ctx context.Context, tenantID ID, id ID, value Customer) error {
	return execute(ctx, r.db, tenantID,
		"INSERT INTO customers (tenant_id, id, company_id, name) VALUES ($1, $2, $3, $4)", id, value.CompanyID, value.Name)
}

func (r *Repository) GetCustomer(ctx context.Context, tenantID ID, id ID) (Customer, error) {
	return get[Customer](ctx, r.db, tenantID,
		"SELECT tenant_id, id, company_id, name FROM customers WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) UpdateCustomer(ctx context.Context, tenantID ID, id ID, value Customer) error {
	return execute(ctx, r.db, tenantID,
		"UPDATE customers SET company_id = $3, name = $4 WHERE tenant_id = $1 AND id = $2", id, value.CompanyID, value.Name)
}

func (r *Repository) DeleteCustomer(ctx context.Context, tenantID ID, id ID) error {
	return execute(ctx, r.db, tenantID, "DELETE FROM customers WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) ListCustomers(ctx context.Context, tenantID ID) ([]Customer, error) {
	return list[Customer](ctx, r.db, tenantID,
		"SELECT tenant_id, id, company_id, name FROM customers WHERE tenant_id = $1 ORDER BY id")
}
