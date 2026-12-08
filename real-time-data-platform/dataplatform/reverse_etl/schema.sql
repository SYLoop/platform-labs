-- Product tables the reverse ETL sync writes. Schema "product" is outside
-- the CDC publication (rtdp_cdc is FOR TABLES IN SCHEMA shop), so these
-- upserts do not flow back into the lake.
CREATE SCHEMA IF NOT EXISTS product;

CREATE TABLE IF NOT EXISTS product.account_risk (
    customer_id       bigint PRIMARY KEY,
    segment           text        NOT NULL,
    risk_flag         text        NOT NULL CHECK (risk_flag IN ('none', 'watch', 'high')),
    max_risk_score    integer     NOT NULL,
    lifetime_orders   bigint      NOT NULL,
    lifetime_captured numeric(14, 2) NOT NULL,
    failed_payments   bigint      NOT NULL,
    updated_at        timestamptz NOT NULL,
    content_hash      text        NOT NULL,
    synced_at         timestamptz NOT NULL,
    mart_run_id       text        NOT NULL
);

CREATE TABLE IF NOT EXISTS product.sync_state (
    mart         text PRIMARY KEY,
    watermark    timestamptz,
    last_run_id  text,
    last_status  text
);

CREATE TABLE IF NOT EXISTS product.sync_run (
    run_id            text PRIMARY KEY,
    mart              text        NOT NULL,
    mode              text        NOT NULL,
    status            text        NOT NULL,
    mart_run_id       text,
    rows_read         bigint,
    rows_inserted     bigint,
    rows_updated      bigint,
    rows_skipped      bigint,
    rows_quarantined  bigint,
    started_at        timestamptz NOT NULL,
    finished_at       timestamptz NOT NULL,
    report            jsonb       NOT NULL
);

CREATE TABLE IF NOT EXISTS product.sync_quarantine (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id       text        NOT NULL,
    customer_id  bigint,
    payload      jsonb       NOT NULL,
    content_hash text        NOT NULL,
    error        text        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS product.sync_request (
    request_id  text PRIMARY KEY,
    mart        text        NOT NULL,
    mode        text        NOT NULL,
    status      text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
