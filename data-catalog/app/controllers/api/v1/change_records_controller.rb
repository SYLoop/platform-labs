module Api
  module V1
    class ChangeRecordsController < BaseController
      MAX_LIMIT = 500

      def index
        scope = ChangeRecord.order(id: :desc)
        scope = scope.where(target_type: params[:target_type]) if params[:target_type]
        scope = scope.where(target_id: params[:target_id]) if params[:target_id]
        limit = params.fetch(:limit, 100).to_i.clamp(1, MAX_LIMIT)
        render json: scope.limit(limit).map { |record| serialize(record) }
      end

      def show
        render json: serialize(ChangeRecord.find(params[:id]))
      end

      private

      def serialize(record)
        {id: record.id, action: record.action, target_type: record.target_type, target_id: record.target_id,
         before: record.before, after: record.after, reason: record.reason, actor: record.actor,
         api_key_id: record.api_key_id, created_at: record.created_at}
      end
    end
  end
end
