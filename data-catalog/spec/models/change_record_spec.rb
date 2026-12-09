require "rails_helper"

RSpec.describe ChangeRecord do
  let(:record) do
    ChangeRecord.record!(action: "spec.event", target_type: "Spec", target_id: nil,
                         before: nil, after: {x: 1}, reason: "because", actor: "system:spec")
  end

  it "is append-only: updates and deletes are refused" do
    expect { record.update!(reason: "rewritten") }.to raise_error(ActiveRecord::ReadOnlyRecord)
    expect { record.destroy }.to raise_error(ActiveRecord::ReadOnlyRecord)
    expect(record.reload.reason).to eq("because")
  end

  it "requires a reason" do
    expect { ChangeRecord.record!(action: "x", target_type: "Spec", target_id: nil, before: nil,
                                  after: nil, reason: "", actor: "system:spec") }
      .to raise_error(Catalog::ReasonRequired)
  end

  it "labels an API key actor with its name" do
    key, _token = issue_key("read")
    expect(ChangeRecord.actor_fields(key)).to eq(actor: "api_key:#{key.name}", api_key: key)
  end
end
