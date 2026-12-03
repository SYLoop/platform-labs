-- Transactional source schema (orders/payments style) in the shared
-- PostgreSQL, database "commerce". Debezium captures every table in
-- schema "shop" through the publication below.
CREATE SCHEMA IF NOT EXISTS shop;

CREATE TABLE IF NOT EXISTS shop.customers (
    customer_id  bigint PRIMARY KEY,
    email        text        NOT NULL,
    full_name    text        NOT NULL,
    phone        text,
    country      char(2)     NOT NULL,
    segment      text        NOT NULL CHECK (segment IN ('consumer', 'smb', 'enterprise')),
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS shop.orders (
    order_id      bigint PRIMARY KEY,
    customer_id   bigint      NOT NULL REFERENCES shop.customers (customer_id),
    status        text        NOT NULL CHECK (status IN ('placed', 'paid', 'shipped', 'cancelled', 'refunded')),
    currency      char(3)     NOT NULL,
    total_amount  numeric(12, 2) NOT NULL CHECK (total_amount >= 0),
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS orders_customer_idx ON shop.orders (customer_id);
CREATE INDEX IF NOT EXISTS orders_created_idx ON shop.orders (created_at);

CREATE TABLE IF NOT EXISTS shop.payments (
    payment_id   bigint PRIMARY KEY,
    order_id     bigint      NOT NULL REFERENCES shop.orders (order_id),
    method       text        NOT NULL CHECK (method IN ('card', 'bank_transfer', 'wallet')),
    card_last4   text,
    amount       numeric(12, 2) NOT NULL CHECK (amount >= 0),
    status       text        NOT NULL CHECK (status IN ('captured', 'failed', 'refunded')),
    risk_score   smallint    NOT NULL CHECK (risk_score BETWEEN 0 AND 100),
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS payments_order_idx ON shop.payments (order_id);
CREATE INDEX IF NOT EXISTS payments_created_idx ON shop.payments (created_at);

-- Deletes carry the full old row, so lake/warehouse consumers (and the
-- erasure job's verification) can attribute a delete to its subject.
ALTER TABLE shop.customers REPLICA IDENTITY FULL;
ALTER TABLE shop.orders    REPLICA IDENTITY FULL;
ALTER TABLE shop.payments  REPLICA IDENTITY FULL;
