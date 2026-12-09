require "rails_helper"

RSpec.describe Classification do
  before { seed_catalog! }

  let!(:actor) { issue_key("manage").first }

  describe "reclassification from public to pii" do
    it "is rejected without confirm_breaking, and nothing is written" do
      row = column("customers", "country")
      before_count = ChangeRecord.count

      expect { row.change!({classification: "pii"}, actor:, reason: "GDPR review") }
        .to raise_error(Catalog::BreakingChangeError, /customers\.country/)
      expect(row.reload.classification).to eq("public")
      expect(ChangeRecord.count).to eq(before_count)
    end

    it "is accepted with confirm_breaking, and the confirmation is recorded" do
      row = column("customers", "country")

      row.change!({classification: "pii"}, actor:, reason: "GDPR review", confirm_breaking: true)

      expect(row.reload.classification).to eq("pii")
      record = ChangeRecord.where(action: "classification.update", target_id: row.id).last
      expect(record.after).to include("classification" => "pii", "confirm_breaking" => true)
    end

    it "is not a breaking change when the class is already pii" do
      row = column("customers", "email")
      expect { row.change!({mask: "email"}, actor:, reason: "mask tweak") }.not_to raise_error
    end
  end

  describe "every write is audited" do
    it "writes one change record with before, after, reason and the API key" do
      row = column("orders", "status")

      expect { row.change!({classification: "financial"}, actor:, reason: "finance owns status now") }
        .to change(ChangeRecord, :count).by(1)

      record = ChangeRecord.last
      expect(record.action).to eq("classification.update")
      expect(record.target_type).to eq("Classification")
      expect(record.before).to eq("classification" => "public")
      expect(record.after).to eq("classification" => "financial")
      expect(record.reason).to eq("finance owns status now")
      expect(record.api_key).to eq(actor)
      expect(record.actor).to start_with("api_key:")
    end

    it "refuses a write without a reason and leaves the row unchanged" do
      row = column("orders", "status")

      expect { row.change!({classification: "financial"}, actor:, reason: nil) }
        .to raise_error(Catalog::ReasonRequired)
      expect(row.reload.classification).to eq("public")
    end

    it "rejects an unknown class" do
      row = column("orders", "status")
      expect { row.change!({classification: "secret"}, actor:, reason: "typo") }
        .to raise_error(ActiveRecord::RecordInvalid)
    end
  end
end
