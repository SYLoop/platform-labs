require "rails_helper"

RSpec.describe ApiKey do
  it "stores only a digest of the token, and authenticates with the token" do
    key, token = issue_key("manage")

    expect(token).to start_with("dcat_")
    expect(key.token_digest).to eq(Digest::SHA256.hexdigest(token))
    expect(ApiKey.where("token_digest = ?", token).exists?).to be false
    expect(ApiKey.authenticate(token)).to eq(key)
    expect(ApiKey.authenticate("dcat_wrong")).to be_nil
  end

  it "is audited at issue time, without the token" do
    key, token = issue_key("read")
    record = ChangeRecord.find_by!(action: "api_key.issue", target_id: key.id)

    expect(record.after).to eq("name" => key.name, "scope" => "read")
    expect(record.to_json).not_to include(token)
  end

  it "stops authenticating once revoked, and the revocation is audited" do
    key, token = issue_key("read")
    admin = issue_key("admin").first

    key.revoke!(actor: admin, reason: "rotation")

    expect(ApiKey.authenticate(token)).to be_nil
    expect(ChangeRecord.where(action: "api_key.revoke", target_id: key.id, reason: "rotation")).to exist
  end

  it "orders scopes: admin allows manage and read, manage allows read, read allows only read" do
    expect(issue_key("admin").first.allows?("read")).to be true
    expect(issue_key("admin").first.allows?("manage")).to be true
    expect(issue_key("manage").first.allows?("manage")).to be true
    expect(issue_key("manage").first.allows?("admin")).to be false
    expect(issue_key("read").first.allows?("manage")).to be false
  end

  it "rejects an unknown scope" do
    expect { ApiKey.issue!(name: "bad", scope: "root", actor: "system:spec", reason: "x") }
      .to raise_error(ActiveRecord::RecordInvalid)
  end
end
