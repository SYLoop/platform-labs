# How a role sees a class: raw, hash (salted pseudonym), mask (the column's mask
# function) or deny. Maps to the YAML `roles:` matrix. The mask function itself
# is on the Classification.
class MaskingRule < ApplicationRecord
  include Auditable

  TREATMENTS = %w[raw hash mask deny].freeze

  validates :role, inclusion: {in: Catalog::Vocabulary::ROLES}
  validates :classification, inclusion: {in: Catalog::Vocabulary::CLASSES.keys}
  validates :role, uniqueness: {scope: :classification}
  validates :treatment, inclusion: {in: TREATMENTS}

  def change!(attrs, actor:, reason:)
    audited_update!(attrs.symbolize_keys, actor:, reason:, action: "masking_rule.update")
  end
end
