-- +goose Up
CREATE TABLE tenants (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    expires_at TIMESTAMPTZ
);
CREATE INDEX tenants_expiry_idx ON tenants (expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE companies (
    id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    opening_balance_pence BIGINT NOT NULL,
    opening_balance_on DATE NOT NULL,
    currency TEXT NOT NULL CHECK (currency = 'GBP'),
    PRIMARY KEY (tenant_id, id)
);

CREATE TABLE customers (
    id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    company_id UUID NOT NULL,
    name TEXT NOT NULL,
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, company_id) REFERENCES companies(tenant_id, id)
);

CREATE TABLE invoices (
    id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    customer_id UUID NOT NULL,
    reference TEXT NOT NULL,
    amount_pence BIGINT NOT NULL CHECK (amount_pence > 0),
    currency TEXT NOT NULL CHECK (currency = 'GBP'),
    issued_on DATE NOT NULL,
    due_on DATE NOT NULL CHECK (due_on >= issued_on),
    paid_on DATE CHECK (paid_on >= issued_on),
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, customer_id) REFERENCES customers(tenant_id, id)
);

CREATE TABLE bills (
    id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    company_id UUID NOT NULL,
    description TEXT NOT NULL,
    amount_pence BIGINT NOT NULL CHECK (amount_pence > 0),
    currency TEXT NOT NULL CHECK (currency = 'GBP'),
    due_on DATE NOT NULL,
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, company_id) REFERENCES companies(tenant_id, id)
);

CREATE TABLE receipts (
    id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    company_id UUID NOT NULL,
    description TEXT NOT NULL,
    amount_pence BIGINT NOT NULL CHECK (amount_pence > 0),
    currency TEXT NOT NULL CHECK (currency = 'GBP'),
    expected_on DATE NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('confirmed', 'uncertain')),
    confidence NUMERIC,
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, company_id) REFERENCES companies(tenant_id, id),
    CHECK ((status = 'confirmed' AND confidence IS NULL)
        OR (status = 'uncertain' AND confidence IS NOT NULL AND confidence BETWEEN 0 AND 1))
);

CREATE TABLE scenarios (
    id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    company_id UUID NOT NULL,
    name TEXT NOT NULL,
    assumptions JSONB NOT NULL CHECK (jsonb_typeof(assumptions) = 'object'),
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, company_id) REFERENCES companies(tenant_id, id)
);

CREATE TABLE forecast_runs (
    id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    scenario_id UUID NOT NULL,
    as_of DATE NOT NULL,
    seed BIGINT NOT NULL,
    results JSONB NOT NULL CHECK (jsonb_typeof(results) = 'object'),
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, scenario_id) REFERENCES scenarios(tenant_id, id)
);

-- +goose Down
DROP TABLE forecast_runs;
DROP TABLE scenarios;
DROP TABLE receipts;
DROP TABLE bills;
DROP TABLE invoices;
DROP TABLE customers;
DROP TABLE companies;
DROP TABLE tenants;
