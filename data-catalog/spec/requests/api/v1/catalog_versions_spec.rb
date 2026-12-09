require "rails_helper"

RSpec.describe "Api::V1 catalog versions", type: :request do
  def json = response.parsed_body

  context "with the catalog seeded" do
    before { seed_catalog! }

    describe "GET /api/v1/catalog_versions" do
      it "lists versions without their documents" do
        get "/api/v1/catalog_versions", headers: auth_headers("read")

        expect(response).to have_http_status(:ok)
        expect(json.first).to include("id", "sha256", "reason")
        expect(json.first).not_to have_key("document")
      end

      it "requires a key" do
        get "/api/v1/catalog_versions"
        expect(response).to have_http_status(:unauthorized)
        expect(json.dig("error", "code")).to eq("unauthorized")
      end
    end

    describe "GET /api/v1/catalog_versions/:id and /latest" do
      it "serves the latest document" do
        get "/api/v1/catalog_versions/latest", headers: auth_headers("read")

        expect(response).to have_http_status(:ok)
        expect(json["document"]["tables"]).to have_key("customers")
        expect(json["sha256"]).to eq(CatalogVersion.latest.sha256)
      end

      it "returns 404 for an unknown version" do
        get "/api/v1/catalog_versions/999999", headers: auth_headers("read")
        expect(response).to have_http_status(:not_found)
      end
    end

    describe "POST /api/v1/catalog_versions" do
      it "publishes a version (manage scope)" do
        post "/api/v1/catalog_versions", params: {reason: "routine publish"}, headers: auth_headers("manage"), as: :json

        expect(response).to have_http_status(:created)
        expect(json["reason"]).to eq("routine publish")
        expect(json["document"]).to be_a(Hash)
      end

      it "refuses a read-scoped key" do
        post "/api/v1/catalog_versions", params: {reason: "x"}, headers: auth_headers("read"), as: :json
        expect(response).to have_http_status(:forbidden)
      end

      it "requires a reason" do
        post "/api/v1/catalog_versions", params: {}, headers: auth_headers("manage"), as: :json
        expect(response).to have_http_status(:bad_request)
      end
    end

    describe "POST /api/v1/catalog_versions/:id/republish" do
      it "re-publishes an earlier version as a new one, and the rollback is audited" do
        good = CatalogVersion.latest
        headers = auth_headers("manage")
        policy = Dataset.find_by!(name: "orders").retention_policy
        patch "/api/v1/retention_policies/#{policy.id}", params: {days: 1, reason: "bad publish"},
                                                         headers:, as: :json
        CatalogVersion.publish!(actor: "system:spec", reason: "bad publish")

        post "/api/v1/catalog_versions/#{good.id}/republish", params: {reason: "revert bad publish"},
                                                              headers:, as: :json

        expect(response).to have_http_status(:created)
        expect(json["source_version_id"]).to eq(good.id)
        expect(json["document"]).to eq(good.document)
        get "/api/v1/change_records", params: {target_type: "CatalogVersion"}, headers: auth_headers("read")
        expect(json.map { |record| record["action"] }).to include("catalog_version.republish")
      end
    end
  end

  context "before any version is published" do
    it "returns 404 for latest" do
      get "/api/v1/catalog_versions/latest", headers: auth_headers("read")
      expect(response).to have_http_status(:not_found)
    end
  end
end
