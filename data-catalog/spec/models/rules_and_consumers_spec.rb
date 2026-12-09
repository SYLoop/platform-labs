require "rails_helper"

RSpec.describe "retention, masking and consumers" do
  before { seed_catalog! }

  let(:actor) { issue_key("manage").first }

  describe RetentionPolicy do
    it "rejects a non-positive window" do
      policy = Dataset.find_by!(name: "orders").retention_policy
      expect { policy.change!({days: 0}, actor:, reason: "bad") }.to raise_error(ActiveRecord::RecordInvalid)
    end

    it "audits a window change with before and after" do
      policy = Dataset.find_by!(name: "orders").retention_policy
      policy.change!({days: 365}, actor:, reason: "shorter window")

      record = ChangeRecord.where(action: "retention_policy.update").last
      expect(record.before).to eq("days" => 730)
      expect(record.after).to eq("days" => 365)
    end
  end

  describe MaskingRule do
    it "rejects a treatment outside raw/hash/mask/deny" do
      rule = MaskingRule.find_by!(role: "reader", classification: "pii")
      expect { rule.change!({treatment: "encrypt"}, actor:, reason: "typo") }.to raise_error(ActiveRecord::RecordInvalid)
    end

    it "audits a treatment change" do
      rule = MaskingRule.find_by!(role: "analyst", classification: "pii")
      rule.change!({treatment: "deny"}, actor:, reason: "tighten analyst access")

      expect(ChangeRecord.where(action: "masking_rule.update", target_id: rule.id).last.after)
        .to eq("treatment" => "deny")
    end
  end

  describe Consumer do
    it "is stale when its pin is not the latest published version" do
      first = CatalogVersion.latest
      consumer = Consumer.register!({name: "masking-generator", pinned_version_id: first.id}, actor:, reason: "onboard")
      expect(consumer).not_to be_stale

      CatalogVersion.publish!(actor: "system:spec", reason: "new version")
      expect(consumer.reload).to be_stale
    end

    it "clears staleness when the consumer re-pins to the latest version" do
      first = CatalogVersion.latest
      consumer = Consumer.register!({name: "retention-job", pinned_version_id: first.id}, actor:, reason: "onboard")
      latest = CatalogVersion.publish!(actor: "system:spec", reason: "new version")

      consumer.change!({pinned_version_id: latest.id}, actor:, reason: "adopt new catalog version")

      expect(consumer.reload).not_to be_stale
    end

    it "is audited at registration" do
      Consumer.register!({name: "reverse-etl"}, actor:, reason: "new consumer")
      expect(ChangeRecord.where(action: "consumer.register").last.reason).to eq("new consumer")
    end

    it "rejects a pin to a version that does not exist" do
      expect { Consumer.register!({name: "ghost", pinned_version_id: 999_999}, actor:, reason: "x") }
        .to raise_error(ActiveRecord::RecordInvalid)
    end
  end
end
