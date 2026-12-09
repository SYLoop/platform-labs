# One column's class (pii / financial / public) and, for pii, its masking function.
class Classification < ApplicationRecord
  include Auditable

  MASKS = %w[email name phone last4].freeze

  belongs_to :dataset

  validates :column_name, presence: true, uniqueness: {scope: :dataset_id}
  validates :classification, inclusion: {in: Catalog::Vocabulary::CLASSES.keys}
  validates :mask, inclusion: {in: MASKS}, allow_nil: true

  # Reclassifying public -> pii is a breaking change for consumers (reverse ETL
  # and the masking generator treat pii differently), so it needs an explicit
  # confirmation, which is recorded in the change history.
  def change!(attrs, actor:, reason:, confirm_breaking: false)
    attrs = attrs.symbolize_keys
    breaking = classification == "public" && attrs[:classification] == "pii"
    if breaking && !confirm_breaking
      raise Catalog::BreakingChangeError,
            "#{dataset.name}.#{column_name}: public -> pii requires confirm_breaking"
    end

    audited_update!(attrs, actor:, reason:, action: "classification.update",
                    extra: breaking ? {confirm_breaking: true} : {})
  end
end
