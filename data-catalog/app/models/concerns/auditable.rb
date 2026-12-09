# Every catalog write goes through audited_update!: one transaction holding the
# row update and its ChangeRecord, so a write without an audit row cannot commit.
module Auditable
  extend ActiveSupport::Concern

  def audited_update!(attrs, actor:, reason:, action:, extra: {})
    raise Catalog::ReasonRequired, "reason is required" if reason.blank?

    transaction do
      before = attrs.keys.index_with { |key| public_send(key) }
      update!(attrs)
      ChangeRecord.record!(action:, target_type: self.class.name, target_id: id,
                           before:, after: attrs.merge(extra), reason:, actor:)
    end
    self
  end
end
