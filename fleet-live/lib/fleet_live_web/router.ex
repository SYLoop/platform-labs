defmodule FleetLiveWeb.Router do
  use FleetLiveWeb, :router

  pipeline :browser do
    plug :accepts, ["html"]
    plug :fetch_session
    plug :fetch_live_flash
    plug :put_root_layout, html: {FleetLiveWeb.Layouts, :root}
    plug :protect_from_forgery
    plug :put_secure_browser_headers
  end

  scope "/", FleetLiveWeb do
    pipe_through :browser

    live "/", FleetLive, :index
  end
end
