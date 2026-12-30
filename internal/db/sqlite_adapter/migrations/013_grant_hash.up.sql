ALTER TABLE client_sessions ADD COLUMN grant_hash TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_client_sessions_grant ON client_sessions (tenant, realm, client_id, grant_hash) WHERE grant_hash <> '';
