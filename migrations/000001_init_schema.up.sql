CREATE TABLE plans (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name text UNIQUE NOT NULL CHECK (trim(name) <> ''),
 capacity integer NOT NULL CHECK (capacity BETWEEN 1 AND 1000000),
 refill_rate double precision NOT NULL CHECK (refill_rate BETWEEN 0.000001 AND 1000000),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE clients (
 id varchar PRIMARY KEY CHECK (trim(id) <> ''),
 name text NOT NULL CHECK (trim(name) <> ''),
 plan_id bigint NOT NULL REFERENCES plans,
 active boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX clients_plan ON clients(plan_id);
CREATE TABLE api_keys (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 client_id varchar NOT NULL REFERENCES clients,
 key_hash varchar(64) UNIQUE NOT NULL CHECK (key_hash ~ '^[0-9a-f]{64}$'),
 active boolean NOT NULL DEFAULT true,
 expires_at timestamptz,
 revoked_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX keys_client ON api_keys(client_id);
CREATE TABLE permissions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name text UNIQUE NOT NULL CHECK (trim(name) <> '')
);
CREATE TABLE plan_permissions (
 plan_id bigint REFERENCES plans,
 permission_id bigint REFERENCES permissions,
 PRIMARY KEY(plan_id,permission_id)
);
CREATE INDEX grants_permission ON plan_permissions(permission_id);
CREATE TABLE routes (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name text UNIQUE NOT NULL CHECK (name ~ '^[A-Za-z0-9_-]+$'),
 method text NOT NULL CHECK (method <> ''),
 path_pattern text NOT NULL CHECK (path_pattern LIKE '/%'),
 strip_prefix text NOT NULL,
 permission_id bigint NOT NULL REFERENCES permissions,
 algorithm text NOT NULL CHECK (algorithm IN ('direct','round_robin','weighted_round_robin')),
 active boolean NOT NULL DEFAULT true,
 UNIQUE(method,path_pattern)
);
CREATE INDEX routes_permission ON routes(permission_id);
CREATE TABLE backends (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 route_id bigint NOT NULL REFERENCES routes,
 url text NOT NULL CHECK (trim(url) <> ''),
 weight integer NOT NULL CHECK (weight BETWEEN 1 AND 10000),
 active boolean NOT NULL DEFAULT true,
 UNIQUE(route_id,url)
);
