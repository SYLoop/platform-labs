require "rails_helper"

RSpec.describe "Api::V1 audit trail, API keys and consumers", type: :request do
  before { seed_catalog! }

  def json = response.parsed_body

  describe "change records" do
    it "lists the audit trail, newest first, filterable by target" do
      row = column("orders", "status")
      row.change!({classification: "financial"}, actor: issue_key("manage").first, reason: "finance")

      get "/api/v1/change_records", params: {target_type: "Classification", target_id: row.id},
                                    headers: auth_headers("read")

      expect(response).to have_http_status(:ok)
      expect(json.first).to include("action" => "classification.update", "reason" => "finance",
                                    "before" => {"classification" => "public"})
    end

    it "shows one record" do
      record = ChangeRecord.last
      get "/api/v1/change_records/#{record.id}", headers: auth_headers("read")
      expect(json["id"]).to eq(record.id)
    end
  end

  describe "API keys" do
    it "issues a key and returns its token exactly once" do
      post "/api/v1/api_keys", params: {name: "masking-generator", scope: "read", reason: "consumer onboarding"},
                               headers: auth_headers("admin"), as: :json

      expect(response).to have_http_status(:created)
      expect(json["token"]).to start_with("dcat_")
      get "/api/v1/api_keys", headers: auth_headers("admin")
      expect(json.map { |key| key.keys }.flatten).not_to include("token", "token_digest")
    end

    it "is admin only" do
      get "/api/v1/api_keys", headers: auth_headers("manage")
      expect(response).to have_http_status(:forbidden)
    end

    it "revokes a key so it stops authenticating" do
      key, token = issue_key("read")

      post "/api/v1/api_keys/#{key.id}/revoke", params: {reason: "rotation"}, headers: auth_headers("admin"), as: :json
      expect(response).to have_http_status(:ok)

      get "/api/v1/catalog_versions", headers: {"Authorization" => "Bearer #{token}"}
      expect(response).to have_http_status(:unauthorized)
    end
  end

  describe "consumers" do
    it "registers a consumer pinned to a version, then reports staleness after a publish" do
      version = CatalogVersion.latest
      post "/api/v1/consumers", params: {name: "masking-generator", pinned_version_id: version.id,
                                         reason: "onboard"}, headers: auth_headers("manage"), as: :json
      expect(response).to have_http_status(:created)

      CatalogVersion.publish!(actor: "system:spec", reason: "newer")
      get "/api/v1/consumers/masking-generator", headers: auth_headers("read")

      expect(json).to include("stale" => true, "pinned_version_id" => version.id)
    end

    it "clears staleness when the consumer adopts the latest version" do
      version = CatalogVersion.latest
      Consumer.register!({name: "retention-job", pinned_version_id: version.id}, actor: "system:spec", reason: "x")
      latest = CatalogVersion.publish!(actor: "system:spec", reason: "newer")

      patch "/api/v1/consumers/retention-job", params: {pinned_version_id: latest.id, reason: "adopt v#{latest.id}"},
                                               headers: auth_headers("manage"), as: :json

      expect(response).to have_http_status(:ok)
      expect(json["stale"]).to be false
    end

    it "lists consumers" do
      Consumer.register!({name: "reverse-etl"}, actor: "system:spec", reason: "x")
      get "/api/v1/consumers", headers: auth_headers("read")
      expect(json.map { |c| c["name"] }).to include("reverse-etl")
    end
  end
end
