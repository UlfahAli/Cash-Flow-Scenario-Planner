-- +goose Up
CREATE TABLE demo_ip_limits (
    ip_key TEXT NOT NULL,
    hour_start TIMESTAMPTZ NOT NULL,
    admissions INTEGER NOT NULL CHECK (admissions > 0),
    PRIMARY KEY (ip_key, hour_start)
);
CREATE TABLE demo_daily_limits (
    day DATE PRIMARY KEY,
    admissions INTEGER NOT NULL CHECK (admissions > 0)
);

-- +goose Down
DROP TABLE demo_daily_limits;
DROP TABLE demo_ip_limits;
