# Domain errors. Controllers map them to HTTP status codes (see Api::V1::BaseController).
module Catalog
  class Error < StandardError; end
  class ReasonRequired < Error; end
  class BreakingChangeError < Error; end
  class SeedError < Error; end
end
