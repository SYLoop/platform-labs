defmodule FleetLive.Release do
  @moduledoc "Release tasks: run from the container with `bin/fleet_live eval 'FleetLive.Release.migrate()'`."

  @app :fleet_live

  def migrate do
    load_app()

    for repo <- Application.fetch_env!(@app, :ecto_repos) do
      {:ok, _, _} = Ecto.Migrator.with_repo(repo, &Ecto.Migrator.run(&1, :up, all: true))
    end
  end

  defp load_app, do: Application.ensure_loaded(@app)
end
