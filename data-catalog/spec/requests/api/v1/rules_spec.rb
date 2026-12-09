require "rails_helper"

RSpec.describe "Api::V1 classifications, retention policies and masking rules", type: :request do
  before { seed_catalog! }

  def json = response.parsed_body

  describe "classifications" do
    it "lists columns, filterable by dataset" do
      get "/api/v1/classifications", params: {dataset: "customers"}, headers: auth_headers("read")

      expect(response).to have_http_status(:ok)
      expect(json.map { |row| row["column"] }).to include("email", "customer_id")
      expect(json.map { |row| row["dataset"] }.uniq).to eq(["customers"])
    end

    it "reclassifies a column with a reason, and the write is audited" do
      row = column("orders", "status")

      patch "/api/v1/classifications/#{row.id}", params: {classification: "financial", reason: "finance owns status"},
                                                 headers: auth_headers("manage"), as: :json

      expect(response).to have_http_status(:ok)
      expect(json["classification"]).to eq("financial")
      expect(ChangeRecord.where(action: "classification.update", target_id: row.id).count).to eq(1)
    end

    it "refuses an unconfirmed public -> pii change with 422 breaking_change" do
      row = column("customers", "country")

      patch "/api/v1/classifications/#{row.id}", params: {classification: "pii", reason: "GDPR"},
                                                 headers: auth_headers("manage"), as: :json

      expect(response).to have_http_status(:unprocessable_content)
      expect(json.dig("error", "code")).to eq("breaking_change")
      expect(row.reload.classification).to eq("public")
    end

    it "accepts the same change with confirm_breaking" do
      row = column("customers", "country")

      patch "/api/v1/classifications/#{row.id}",
            params: {classification: "pii", reason: "GDPR", confirm_breaking: true},
            headers: auth_headers("manage"), as: :json

      expect(response).to have_http_status(:ok)
      expect(row.reload.classification).to eq("pii")
    end

    it "needs the manage scope to write" do
      row = column("orders", "status")
      patch "/api/v1/classifications/#{row.id}", params: {classification: "financial", reason: "x"},
                                                 headers: auth_headers("read"), as: :json
      expect(response).to have_http_status(:forbidden)
    end
  end

  describe "retention policies" do
    it "lists policies with their erasure action" do
      get "/api/v1/retention_policies", headers: auth_headers("read")

      customers = json.find { |policy| policy["dataset"] == "customers" }
      expect(customers).to include("rule" => "R-CUST-ANON-3Y", "days" => 1095, "erasure_action" => "anonymize")
    end

    it "updates a window, audited" do
      policy = Dataset.find_by!(name: "orders").retention_policy

      patch "/api/v1/retention_policies/#{policy.id}", params: {days: 365, reason: "shorter window"},
                                                       headers: auth_headers("manage"), as: :json

      expect(response).to have_http_status(:ok)
      expect(json["days"]).to eq(365)
      expect(ChangeRecord.where(action: "retention_policy.update", target_id: policy.id).last.before)
        .to eq("days" => 730)
    end

    it "rejects a bad value with 422" do
      policy = Dataset.find_by!(name: "orders").retention_policy
      patch "/api/v1/retention_policies/#{policy.id}", params: {days: -1, reason: "oops"},
                                                       headers: auth_headers("manage"), as: :json
      expect(response).to have_http_status(:unprocessable_content)
    end
  end

  describe "masking rules" do
    it "lists the role matrix" do
      get "/api/v1/masking_rules", headers: auth_headers("read")
      reader_pii = json.find { |rule| rule["role"] == "reader" && rule["classification"] == "pii" }
      expect(reader_pii["treatment"]).to eq("mask")
    end

    it "updates a treatment, audited, and requires a reason" do
      rule = MaskingRule.find_by!(role: "analyst", classification: "pii")

      patch "/api/v1/masking_rules/#{rule.id}", params: {treatment: "deny"}, headers: auth_headers("manage"), as: :json
      expect(response).to have_http_status(:bad_request)

      patch "/api/v1/masking_rules/#{rule.id}", params: {treatment: "deny", reason: "tighten"},
                                                headers: auth_headers("manage"), as: :json
      expect(response).to have_http_status(:ok)
      expect(rule.reload.treatment).to eq("deny")
    end
  end
end
