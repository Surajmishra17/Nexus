CREATE TABLE administrators (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 email text UNIQUE NOT NULL CHECK(email=lower(trim(email)) AND email<>''),
 display_name text NOT NULL CHECK(trim(display_name)<>''),
 password_hash text NOT NULL,
 role text NOT NULL CHECK(role IN ('viewer','admin')),
 active boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 password_changed_at timestamptz NOT NULL DEFAULT now(),
 last_login_at timestamptz
);
CREATE TABLE admin_sessions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 administrator_id bigint NOT NULL REFERENCES administrators ON DELETE CASCADE,
 token_hash text UNIQUE NOT NULL CHECK(length(token_hash)=64),
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,
 revoked_at timestamptz
);
CREATE INDEX sessions_owner ON admin_sessions(administrator_id,expires_at);
CREATE TABLE audit_logs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 administrator_id bigint REFERENCES administrators ON DELETE SET NULL,
 action text NOT NULL, resource_type text NOT NULL, resource_id text NOT NULL,
 sanitized_old_value jsonb, sanitized_new_value jsonb,
 request_id text NOT NULL, created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX audit_resource ON audit_logs(resource_type,resource_id,id DESC);
CREATE INDEX audit_time ON audit_logs(created_at DESC);
ALTER TABLE api_keys ADD COLUMN name text NOT NULL DEFAULT 'Legacy key';
ALTER TABLE plans ADD COLUMN version bigint NOT NULL DEFAULT 1;
ALTER TABLE clients ADD COLUMN version bigint NOT NULL DEFAULT 1;
ALTER TABLE routes ADD COLUMN version bigint NOT NULL DEFAULT 1;
ALTER TABLE backends ADD COLUMN version bigint NOT NULL DEFAULT 1;
ALTER TABLE api_keys ADD COLUMN version bigint NOT NULL DEFAULT 1;
