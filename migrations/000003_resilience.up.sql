ALTER TABLE routes
 ADD COLUMN max_retries integer NOT NULL DEFAULT 2 CHECK (max_retries BETWEEN 0 AND 5),
 ADD COLUMN retry_base_delay_ms integer NOT NULL DEFAULT 100 CHECK (retry_base_delay_ms BETWEEN 1 AND 10000),
 ADD COLUMN retry_max_delay_ms integer NOT NULL DEFAULT 1000 CHECK (retry_max_delay_ms BETWEEN 1 AND 30000),
 ADD COLUMN attempt_timeout_ms integer NOT NULL DEFAULT 2000 CHECK (attempt_timeout_ms BETWEEN 1 AND 120000),
 ADD COLUMN total_timeout_ms integer NOT NULL DEFAULT 6000 CHECK (total_timeout_ms BETWEEN 1 AND 300000),
 ADD COLUMN failure_threshold integer NOT NULL DEFAULT 5 CHECK (failure_threshold BETWEEN 1 AND 1000),
 ADD COLUMN success_threshold integer NOT NULL DEFAULT 2 CHECK (success_threshold BETWEEN 1 AND 100),
 ADD COLUMN open_timeout_ms integer NOT NULL DEFAULT 15000 CHECK (open_timeout_ms BETWEEN 100 AND 600000),
 ADD COLUMN max_concurrent_requests integer NOT NULL DEFAULT 100 CHECK (max_concurrent_requests BETWEEN 1 AND 10000),
 ADD CHECK (retry_base_delay_ms <= retry_max_delay_ms),
 ADD CHECK (attempt_timeout_ms <= total_timeout_ms);

UPDATE routes SET max_retries=0 WHERE name='orders' AND algorithm='direct';
