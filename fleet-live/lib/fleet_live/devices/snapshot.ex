defmodule FleetLive.Devices.Snapshot do
  @moduledoc "Last-known reading for one device at one site (table `device_snapshots`)."

  use Ecto.Schema

  schema "device_snapshots" do
    field :site, :string
    field :device_id, :string
    field :seq, :integer
    field :robot_class, :string
    field :device_ts, :utc_datetime_usec
    field :battery_pct, :float
    field :battery_voltage, :float
    field :position_x, :float
    field :position_y, :float
    field :position_heading, :float
    field :motor_temp_c, {:array, :float}, default: []
    field :error_flags, {:array, :string}, default: []
    field :fw_version, :string
    field :received_at, :utc_datetime_usec
  end
end
