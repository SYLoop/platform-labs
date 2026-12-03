# Phase 2 (GATED on a Snowflake trial account): warehouse, database,
# schemas and the three access roles mirroring the DuckDB phase
# (admin / analyst / reader) plus loader/transformer service roles.
# Validated offline only (`tofu init -backend=false && tofu validate`);
# never applied without the account. Masking policies and tags are
# generated from catalog/classification.yaml into
# snowflake/generated/governance.sql, not hand-written here.
provider "snowflake" {
  organization_name = var.organization_name
  account_name      = var.account_name
  user              = var.admin_user
  authenticator     = "SNOWFLAKE_JWT"
  private_key       = var.admin_private_key
  role              = "ACCOUNTADMIN"
}

resource "snowflake_warehouse" "rtdp" {
  name           = "RTDP_WH"
  warehouse_size = "XSMALL"
  auto_suspend   = 60
  auto_resume    = true
  comment        = "Real-Time Data Platform (side project) - phase 2 warehouse"
}

resource "snowflake_database" "rtdp" {
  name    = "RTDP"
  comment = "Real-Time Data Platform (side project)"
}

resource "snowflake_schema" "this" {
  for_each = toset(["RAW", "STAGING", "MARTS", "GOVERNANCE"])
  database = snowflake_database.rtdp.name
  name     = each.key
}

resource "snowflake_account_role" "this" {
  for_each = toset(var.roles)
  name     = each.key
  comment  = "Real-Time Data Platform role"
}

resource "snowflake_grant_privileges_to_account_role" "warehouse_usage" {
  for_each          = toset(var.roles)
  account_role_name = snowflake_account_role.this[each.key].name
  privileges        = ["USAGE"]
  on_account_object {
    object_type = "WAREHOUSE"
    object_name = snowflake_warehouse.rtdp.name
  }
}

resource "snowflake_grant_privileges_to_account_role" "marts_read" {
  for_each          = toset(["RTDP_ADMIN", "RTDP_ANALYST", "RTDP_READER"])
  account_role_name = snowflake_account_role.this[each.key].name
  privileges        = ["SELECT"]
  on_schema_object {
    future {
      object_type_plural = "TABLES"
      in_schema          = "\"${snowflake_database.rtdp.name}\".\"${snowflake_schema.this["MARTS"].name}\""
    }
  }
}
