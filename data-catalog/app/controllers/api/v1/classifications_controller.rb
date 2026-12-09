module Api
  module V1
    class ClassificationsController < BaseController
      before_action(only: %i[update]) { require_scope!("manage") }

      def index
        scope = Classification.joins(:dataset).includes(:dataset).order("datasets.name", "classifications.column_name")
        scope = scope.where(datasets: {name: params[:dataset]}) if params[:dataset]
        render json: scope.map { |row| serialize(row) }
      end

      def update
        row = Classification.find(params[:id])
        row.change!(params.permit(:classification, :mask).to_h, actor: current_key, reason:,
                                                                 confirm_breaking: confirm_breaking?)
        render json: serialize(row)
      end

      private

      def serialize(row)
        {id: row.id, dataset: row.dataset.name, column: row.column_name,
         classification: row.classification, mask: row.mask}
      end
    end
  end
end
