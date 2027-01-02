DROP TABLE audit_logs,admin_sessions,administrators;
ALTER TABLE api_keys DROP COLUMN name;
ALTER TABLE plans DROP COLUMN version;
ALTER TABLE clients DROP COLUMN version;
ALTER TABLE routes DROP COLUMN version;
ALTER TABLE backends DROP COLUMN version;
ALTER TABLE api_keys DROP COLUMN version;
