defmodule FleetLive.Repo.Migrations.CreateDeviceSnapshots do
  use Ecto.Migration

  def change do
    create table(:device_snapshots) do
      add :site, :string, null: false
      add :device_id, :string, null: false
      add :seq, :bigint, null: false
      add :robot_class, :string, null: false
      add :device_ts, :timestamptz, null: false
      add :battery_pct, :float, null: false
      add :battery_voltage, :float, null: false
      add :position_x, :float
      add :position_y, :float
      add :position_heading, :float
      add :motor_temp_c, {:array, :float}, null: false, default: []
      add :error_flags, {:array, :string}, null: false, default: []
      add :fw_version, :string
      add :received_at, :timestamptz, null: false
    end

    create unique_index(:device_snapshots, [:site, :device_id])
  end
end
