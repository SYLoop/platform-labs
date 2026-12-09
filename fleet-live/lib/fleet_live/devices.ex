defmodule FleetLive.Devices do
  @moduledoc """
  Last-known device state in PostgreSQL: one row per site and device.
  Writes are guarded by `seq`, so an older reading can never overwrite a newer one.
  """

  import Ecto.Query

  alias FleetLive.{Devices.Snapshot, Repo}

  @upsert """
  INSERT INTO device_snapshots (site, device_id, seq, robot_class, device_ts, battery_pct, battery_voltage,
    position_x, position_y, position_heading, motor_temp_c, error_flags, fw_version, received_at)
  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
  ON CONFLICT (site, device_id) DO UPDATE SET
    seq = EXCLUDED.seq, robot_class = EXCLUDED.robot_class, device_ts = EXCLUDED.device_ts,
    battery_pct = EXCLUDED.battery_pct, battery_voltage = EXCLUDED.battery_voltage,
    position_x = EXCLUDED.position_x, position_y = EXCLUDED.position_y,
    position_heading = EXCLUDED.position_heading, motor_temp_c = EXCLUDED.motor_temp_c,
    error_flags = EXCLUDED.error_flags, fw_version = EXCLUDED.fw_version,
    received_at = EXCLUDED.received_at
  WHERE device_snapshots.device_ts < EXCLUDED.device_ts OR device_snapshots.seq < EXCLUDED.seq
  """

  def last_known(site) do
    Repo.all(from s in Snapshot, where: s.site == ^site, order_by: s.device_id)
  end

  @doc "Converts a stored row into the in-memory device shape the fleet process keeps."
  def to_device(%Snapshot{} = s) do
    %{
      seq: s.seq,
      ts: s.device_ts,
      robot_class: s.robot_class,
      battery_pct: s.battery_pct,
      battery_voltage: s.battery_voltage,
      position: position(s),
      motor_temp_c: s.motor_temp_c,
      error_flags: s.error_flags,
      fw_version: s.fw_version,
      seen_at: DateTime.to_unix(s.received_at, :millisecond),
      persisted_at: 0
    }
  end

  @doc "Writes the reading as the device's last-known state. `received_ms` is when the page got it."
  def upsert(site, reading, received_ms) do
    pos = reading.position

    Repo.query!(@upsert, [
      site,
      reading.device_id,
      reading.seq,
      reading.robot_class,
      reading.ts,
      reading.battery_pct,
      reading.battery_voltage,
      pos && pos.x,
      pos && pos.y,
      pos && pos.heading,
      reading.motor_temp_c,
      reading.error_flags,
      reading.fw_version,
      DateTime.from_unix!(received_ms, :millisecond)
    ])
  end

  defp position(%Snapshot{position_x: nil}), do: nil

  defp position(%Snapshot{} = s),
    do: %{x: s.position_x, y: s.position_y, heading: s.position_heading}
end
