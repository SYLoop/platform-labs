create table if not exists devices (
  fleet_id    text             not null,
  id          text             not null,
  name        text             not null,
  kind        text             not null,
  status      text             not null check (status in ('active', 'faulted', 'decommissioned')),
  battery     integer          not null check (battery between 0 and 100),
  x           double precision not null default 0,
  y           double precision not null default 0,
  error       text             not null default '',
  created_at  timestamptz      not null,
  updated_at  timestamptz      not null,
  primary key (fleet_id, id)
);

create index if not exists devices_fleet_status_idx on devices (fleet_id, status);
