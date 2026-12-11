# Phase 2: Snowflake warehouse, database, schemas, the access roles
# mirroring the DuckDB phase (admin / analyst / reader), the service roles
# (loader / transformer / governance / activation), the grants each one
# needs, and a resource monitor that caps the warehouse's credits.
# Applied to a Snowflake trial account on 2026-12-11 (see ../../../snowflake/README.md).
# Masking policies and tags are generated from catalog/classification.yaml
# into snowflake/generated/governance.sql, not hand-written here.
provider "snowflake" {
  organization_name = var.organization_name
  account_name      = var.account_name
  user              = var.admin_user
  # Key pair (SNOWFLAKE_JWT, TF_VAR_admin_private_key) or, for a trial
  # account bootstrapped by a person, password (TF_VAR_admin_password).
  authenticator = var.admin_private_key != "" ? "SNOWFLAKE_JWT" : "SNOWFLAKE"
  private_key   = var.admin_private_key != "" ? var.admin_private_key : null
  password      = var.admin_private_key != "" ? null : var.admin_password
  role          = "ACCOUNTADMIN"
}

resource "snowflake_resource_monitor" "rtdp" {
  name            = "RTDP_MONITOR"
  credit_quota    = var.credit_quota
  frequency       = "MONTHLY"
  start_timestamp = "IMMEDIATELY"
  notify_triggers = [50, 80]
  suspend_trigger = 100
}

resource "snowflake_warehouse" "rtdp" {
  name                = "RTDP_WH"
  warehouse_size      = "XSMALL"
  auto_suspend        = 60
  auto_resume         = true
  initially_suspended = true
  resource_monitor    = snowflake_resource_monitor.rtdp.name
  comment             = "Real-Time Data Platform (side project) - phase 2 warehouse"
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

locals {
  db = snowflake_database.rtdp.name
  # role -> schemas it may USE
  schema_usage = {
    RTDP_ADMIN       = ["RAW", "STAGING", "MARTS", "GOVERNANCE"]
    RTDP_ANALYST     = ["STAGING", "MARTS"]
    RTDP_READER      = ["STAGING", "MARTS"]
    RTDP_LOADER      = ["RAW"]
    RTDP_TRANSFORMER = ["RAW", "STAGING", "MARTS"]
    RTDP_GOVERNANCE  = ["RAW", "GOVERNANCE"]
    RTDP_ACTIVATION  = ["MARTS"]
  }
  schema_usage_pairs = merge([
    for role, schemas in local.schema_usage : { for sc in schemas : "${role}.${sc}" => { role = role, schema = sc } }
  ]...)
}

resource "snowflake_grant_privileges_to_account_role" "database_usage" {
  for_each          = toset(var.roles)
  account_role_name = snowflake_account_role.this[each.key].name
  privileges        = ["USAGE"]
  on_account_object {
    object_type = "DATABASE"
    object_name = local.db
  }
}

resource "snowflake_grant_privileges_to_account_role" "schema_usage" {
  for_each          = local.schema_usage_pairs
  account_role_name = snowflake_account_role.this[each.value.role].name
  privileges        = ["USAGE"]
  on_schema {
    schema_name = "\"${local.db}\".\"${snowflake_schema.this[each.value.schema].name}\""
  }
}

# Loader: lands the change log in RAW (tables, an internal stage, COPY).
resource "snowflake_grant_privileges_to_account_role" "loader_raw" {
  account_role_name = snowflake_account_role.this["RTDP_LOADER"].name
  privileges        = ["CREATE TABLE", "CREATE STAGE", "CREATE FILE FORMAT"]
  on_schema {
    schema_name = "\"${local.db}\".\"${snowflake_schema.this["RAW"].name}\""
  }
}

# Transformer (dbt): reads RAW, builds views in STAGING and tables in MARTS.
resource "snowflake_grant_privileges_to_account_role" "transformer_build" {
  for_each          = toset(["STAGING", "MARTS"])
  account_role_name = snowflake_account_role.this["RTDP_TRANSFORMER"].name
  privileges        = ["CREATE TABLE", "CREATE VIEW"]
  on_schema {
    schema_name = "\"${local.db}\".\"${snowflake_schema.this[each.key].name}\""
  }
}

resource "snowflake_grant_privileges_to_account_role" "transformer_raw_read" {
  account_role_name = snowflake_account_role.this["RTDP_TRANSFORMER"].name
  privileges        = ["SELECT"]
  on_schema_object {
    future {
      object_type_plural = "TABLES"
      in_schema          = "\"${local.db}\".\"${snowflake_schema.this["RAW"].name}\""
    }
  }
}

# Consumers see staging views (masked by policy at query time) and marts.
resource "snowflake_grant_privileges_to_account_role" "staging_read" {
  for_each          = toset(["RTDP_ADMIN", "RTDP_ANALYST", "RTDP_READER"])
  account_role_name = snowflake_account_role.this[each.key].name
  privileges        = ["SELECT"]
  on_schema_object {
    future {
      object_type_plural = "VIEWS"
      in_schema          = "\"${local.db}\".\"${snowflake_schema.this["STAGING"].name}\""
    }
  }
}

# Reverse ETL service role reads only the marts.
resource "snowflake_grant_privileges_to_account_role" "activation_marts" {
  account_role_name = snowflake_account_role.this["RTDP_ACTIVATION"].name
  privileges        = ["SELECT"]
  on_schema_object {
    future {
      object_type_plural = "TABLES"
      in_schema          = "\"${local.db}\".\"${snowflake_schema.this["MARTS"].name}\""
    }
  }
}

# Governance: owns tags and masking policies, applies them account-wide.
resource "snowflake_grant_privileges_to_account_role" "governance_schema" {
  account_role_name = snowflake_account_role.this["RTDP_GOVERNANCE"].name
  privileges        = ["CREATE TAG", "CREATE MASKING POLICY"]
  on_schema {
    schema_name = "\"${local.db}\".\"${snowflake_schema.this["GOVERNANCE"].name}\""
  }
}

resource "snowflake_grant_privileges_to_account_role" "governance_apply" {
  account_role_name = snowflake_account_role.this["RTDP_GOVERNANCE"].name
  privileges        = ["APPLY MASKING POLICY", "APPLY TAG"]
  on_account        = true
}

# Role hierarchy: SYSADMIN manages every RTDP role; the bootstrap user can
# assume them (to run the loader, dbt and the masking proof).
resource "snowflake_grant_account_role" "to_sysadmin" {
  for_each         = toset(var.roles)
  role_name        = snowflake_account_role.this[each.key].name
  parent_role_name = "SYSADMIN"
}

resource "snowflake_grant_account_role" "to_operator" {
  for_each  = toset(var.roles)
  role_name = snowflake_account_role.this[each.key].name
  user_name = var.admin_user
}
