DROP INDEX idx_client_sessions_grant;
ALTER TABLE client_sessions DROP COLUMN grant_hash;
