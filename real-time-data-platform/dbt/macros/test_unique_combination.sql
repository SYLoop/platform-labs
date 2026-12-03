{% test dbt_utils_free_unique_combination(model, columns) %}
-- Unique combination of columns, without a package dependency.
select {{ columns | join(', ') }}, count(*) as n
from {{ model }}
group by {{ columns | join(', ') }}
having count(*) > 1
{% endtest %}
