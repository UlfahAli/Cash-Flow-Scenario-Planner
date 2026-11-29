-- +goose Up
CREATE TABLE forecast_narratives (
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    run_key TEXT NOT NULL,
    facts JSONB NOT NULL CHECK (jsonb_typeof(facts) = 'object'),
    state TEXT NOT NULL DEFAULT 'ready' CHECK (state IN ('ready', 'pending', 'generated', 'unavailable', 'invalid')),
    narrative TEXT NOT NULL DEFAULT '',
    reservation_day DATE,
    reserved_pence BIGINT NOT NULL DEFAULT 0 CHECK (reserved_pence >= 0),
    PRIMARY KEY (tenant_id, run_key)
);

CREATE TABLE llm_daily_usage (
    day DATE PRIMARY KEY,
    spend_pence BIGINT NOT NULL CHECK (spend_pence >= 0)
);

CREATE TABLE llm_rate_limits (
    tenant_id UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    attempts TIMESTAMPTZ[] NOT NULL DEFAULT '{}'
);

-- +goose Down
DROP TABLE llm_rate_limits;
DROP TABLE llm_daily_usage;
DROP TABLE forecast_narratives;
