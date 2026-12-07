-- Shared Postgres database fleetlab. state-writer is the sole writer of the
-- uplink tables. fleet-api inserts command_log only.
CREATE SCHEMA IF NOT EXISTS twin;

CREATE TABLE IF NOT EXISTS twin.device_shadow (
  device_id        text PRIMARY KEY,
  site             text NOT NULL,
  robot_class      text NOT NULL CHECK (robot_class IN ('sim','virtual')),
  desired          jsonb NOT NULL DEFAULT '{}',
  reported         jsonb NOT NULL DEFAULT '{}',
  desired_version  bigint NOT NULL DEFAULT 0,
  reported_version bigint NOT NULL DEFAULT 0,
  online           boolean NOT NULL DEFAULT false,
  last_seen_at     timestamptz,
  stale            boolean NOT NULL DEFAULT true,
  updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS device_registry (
  device_id text PRIMARY KEY,
  site text NOT NULL,
  robot_class text NOT NULL,
  enabled boolean NOT NULL DEFAULT true,
  labels jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (site, device_id)
);

CREATE TABLE IF NOT EXISTS device_state (
  device_id text PRIMARY KEY REFERENCES device_registry(device_id) ON DELETE CASCADE,
  seq bigint NOT NULL,
  state jsonb NOT NULL,
  online boolean NOT NULL DEFAULT false,
  last_seen_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS telemetry_hot (
  device_id text NOT NULL,
  seq bigint NOT NULL,
  received_at timestamptz NOT NULL,
  payload jsonb NOT NULL,
  PRIMARY KEY (device_id, seq, received_at)
);

CREATE TABLE IF NOT EXISTS command_log (
  command_id uuid PRIMARY KEY,
  device_id text NOT NULL,
  type text NOT NULL,
  status text NOT NULL,
  payload jsonb NOT NULL,
  published_at timestamptz,
  acked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
