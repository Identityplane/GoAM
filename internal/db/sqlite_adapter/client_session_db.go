package sqlite_adapter

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Identityplane/GoAM/pkg/db"
	"github.com/Identityplane/GoAM/pkg/model"
)

type SQLiteClientSessionDB struct {
	db *sql.DB
}

// NewClientSessionDB creates a new ClientSessionDB instance
func NewClientSessionDB(db *sql.DB) (db.ClientSessionDB, error) {

	// Check if the connection works and flows table exists by executing a query
	_, err := db.Exec(`
		SELECT 1 FROM client_sessions LIMIT 1
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to check if flows table exists: %w", err)
	}

	return &SQLiteClientSessionDB{db: db}, nil
}

func (s *SQLiteClientSessionDB) CreateClientSession(ctx context.Context, tenant, realm string, session *model.ClientSession) error {
	return insertClientSession(ctx, s.db, tenant, realm, session)
}

func insertClientSession(ctx context.Context, executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, tenant, realm string, session *model.ClientSession) error {

	// Esnure realm and tenant are matching
	if session.Tenant != tenant || session.Realm != realm {
		return fmt.Errorf("tenant and realm do not match")
	}

	// Convert claims to JSON string for SQLite
	claimsJSON := ""
	if session.Claims != nil {
		claimsBytes, err := json.Marshal(session.Claims)
		if err != nil {
			return fmt.Errorf("failed to marshal claims: %w", err)
		}
		claimsJSON = string(claimsBytes)
	}

	query := `
		INSERT INTO client_sessions (
			tenant, realm, client_session_id, client_id, grant_type,
			access_token_hash, refresh_token_hash, auth_code_hash,
			user_id, scope, login_session_state_json, code_challenge, code_challenge_method, created, expire, claims, grant_hash
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	_, err := executor.ExecContext(ctx, query,
		session.Tenant,
		session.Realm,
		session.ClientSessionID,
		session.ClientID,
		session.GrantType,
		session.AccessTokenHash,
		session.RefreshTokenHash,
		session.AuthCodeHash,
		session.UserID,
		session.Scope,
		session.LoginSessionJson,
		session.CodeChallenge,
		session.CodeChallengeMethod,
		session.Created.Format(time.RFC3339),
		session.Expire.Format(time.RFC3339),
		claimsJSON,
		session.GrantHash,
	)
	if err != nil {
		return fmt.Errorf("failed to create client session: %w", err)
	}

	return nil
}

func (s *SQLiteClientSessionDB) GetClientSessionByID(ctx context.Context, tenant, realm, sessionID string) (*model.ClientSession, error) {
	query := `
		SELECT tenant, realm, client_session_id, client_id, grant_type,
		       access_token_hash, refresh_token_hash, auth_code_hash,
		       user_id, scope, login_session_state_json, code_challenge, code_challenge_method, created, expire, claims
		FROM client_sessions
		WHERE tenant = ? AND realm = ? AND client_session_id = ?
	`

	var session model.ClientSession
	var createdStr, expireStr string
	var claimsJSON sql.NullString

	err := s.db.QueryRowContext(ctx, query, tenant, realm, sessionID).Scan(
		&session.Tenant,
		&session.Realm,
		&session.ClientSessionID,
		&session.ClientID,
		&session.GrantType,
		&session.AccessTokenHash,
		&session.RefreshTokenHash,
		&session.AuthCodeHash,
		&session.UserID,
		&session.Scope,
		&session.LoginSessionJson,
		&session.CodeChallenge,
		&session.CodeChallengeMethod,
		&createdStr,
		&expireStr,
		&claimsJSON,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get client session: %w", err)
	}

	// Parse timestamps
	created, _ := time.Parse(time.RFC3339, createdStr)
	expire, _ := time.Parse(time.RFC3339, expireStr)

	// Convert to local time to match PostgreSQL behavior
	session.Created = created.Local()
	session.Expire = expire.Local()

	// Parse claims JSON
	if claimsJSON.Valid && claimsJSON.String != "" {
		session.Claims = make(map[string]interface{})
		if err := json.Unmarshal([]byte(claimsJSON.String), &session.Claims); err != nil {
			return nil, fmt.Errorf("failed to unmarshal claims: %w", err)
		}
	}

	return &session, nil
}

func (s *SQLiteClientSessionDB) GetClientSessionByAccessToken(ctx context.Context, tenant, realm, accessTokenHash string) (*model.ClientSession, error) {
	query := `
		SELECT tenant, realm, client_session_id, client_id, grant_type,
		       access_token_hash, refresh_token_hash, auth_code_hash,
		       user_id, scope, login_session_state_json, code_challenge, code_challenge_method, created, expire, claims
		FROM client_sessions
		WHERE tenant = ? AND realm = ? AND access_token_hash = ?
	`

	var session model.ClientSession
	var createdStr, expireStr string
	var claimsJSON sql.NullString

	err := s.db.QueryRowContext(ctx, query, tenant, realm, accessTokenHash).Scan(
		&session.Tenant,
		&session.Realm,
		&session.ClientSessionID,
		&session.ClientID,
		&session.GrantType,
		&session.AccessTokenHash,
		&session.RefreshTokenHash,
		&session.AuthCodeHash,
		&session.UserID,
		&session.Scope,
		&session.LoginSessionJson,
		&session.CodeChallenge,
		&session.CodeChallengeMethod,
		&createdStr,
		&expireStr,
		&claimsJSON,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get client session by access token: %w", err)
	}

	// Parse timestamps
	created, _ := time.Parse(time.RFC3339, createdStr)
	expire, _ := time.Parse(time.RFC3339, expireStr)

	// Convert to local time to match PostgreSQL behavior
	session.Created = created.Local()
	session.Expire = expire.Local()

	// Parse claims JSON
	if claimsJSON.Valid && claimsJSON.String != "" {
		session.Claims = make(map[string]interface{})
		if err := json.Unmarshal([]byte(claimsJSON.String), &session.Claims); err != nil {
			return nil, fmt.Errorf("failed to unmarshal claims: %w", err)
		}
	}

	return &session, nil
}

func (s *SQLiteClientSessionDB) GetClientSessionByRefreshToken(ctx context.Context, tenant, realm, refreshTokenHash string) (*model.ClientSession, error) {
	query := `
		SELECT tenant, realm, client_session_id, client_id, grant_type,
		       access_token_hash, refresh_token_hash, auth_code_hash,
		       user_id, scope, login_session_state_json, code_challenge, code_challenge_method, created, expire, claims, grant_hash
		FROM client_sessions
		WHERE tenant = ? AND realm = ? AND refresh_token_hash = ?
	`

	var session model.ClientSession
	var createdStr, expireStr string
	var claimsJSON sql.NullString

	err := s.db.QueryRowContext(ctx, query, tenant, realm, refreshTokenHash).Scan(
		&session.Tenant,
		&session.Realm,
		&session.ClientSessionID,
		&session.ClientID,
		&session.GrantType,
		&session.AccessTokenHash,
		&session.RefreshTokenHash,
		&session.AuthCodeHash,
		&session.UserID,
		&session.Scope,
		&session.LoginSessionJson,
		&session.CodeChallenge,
		&session.CodeChallengeMethod,
		&createdStr,
		&expireStr,
		&claimsJSON, &session.GrantHash,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get client session by refresh token: %w", err)
	}

	// Parse timestamps
	created, _ := time.Parse(time.RFC3339, createdStr)
	expire, _ := time.Parse(time.RFC3339, expireStr)

	// Convert to local time to match PostgreSQL behavior
	session.Created = created.Local()
	session.Expire = expire.Local()

	// Parse claims JSON
	if claimsJSON.Valid && claimsJSON.String != "" {
		session.Claims = make(map[string]interface{})
		if err := json.Unmarshal([]byte(claimsJSON.String), &session.Claims); err != nil {
			return nil, fmt.Errorf("failed to unmarshal claims: %w", err)
		}
	}

	return &session, nil
}

func (s *SQLiteClientSessionDB) GetClientSessionByAuthCode(ctx context.Context, tenant, realm, authCodeHash string) (*model.ClientSession, error) {
	query := `
		SELECT tenant, realm, client_session_id, client_id, grant_type,
		       access_token_hash, refresh_token_hash, auth_code_hash,
		       user_id, scope, login_session_state_json, code_challenge, code_challenge_method, created, expire, claims
		FROM client_sessions
		WHERE tenant = ? AND realm = ? AND auth_code_hash = ?
	`

	var session model.ClientSession
	var createdStr, expireStr string
	var claimsJSON sql.NullString

	err := s.db.QueryRowContext(ctx, query, tenant, realm, authCodeHash).Scan(
		&session.Tenant,
		&session.Realm,
		&session.ClientSessionID,
		&session.ClientID,
		&session.GrantType,
		&session.AccessTokenHash,
		&session.RefreshTokenHash,
		&session.AuthCodeHash,
		&session.UserID,
		&session.Scope,
		&session.LoginSessionJson,
		&session.CodeChallenge,
		&session.CodeChallengeMethod,
		&createdStr,
		&expireStr,
		&claimsJSON,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get client session by auth code: %w", err)
	}

	// Parse timestamps
	created, _ := time.Parse(time.RFC3339, createdStr)
	expire, _ := time.Parse(time.RFC3339, expireStr)

	// Convert to local time to match PostgreSQL behavior
	session.Created = created.Local()
	session.Expire = expire.Local()

	// Parse claims JSON
	if claimsJSON.Valid && claimsJSON.String != "" {
		session.Claims = make(map[string]interface{})
		if err := json.Unmarshal([]byte(claimsJSON.String), &session.Claims); err != nil {
			return nil, fmt.Errorf("failed to unmarshal claims: %w", err)
		}
	}

	return &session, nil
}

func (s *SQLiteClientSessionDB) ListClientSessions(ctx context.Context, tenant, realm, clientID string) ([]model.ClientSession, error) {
	query := `
		SELECT tenant, realm, client_session_id, client_id, grant_type,
		       access_token_hash, refresh_token_hash, auth_code_hash,
		       user_id, scope, login_session_state_json, code_challenge, code_challenge_method, created, expire, claims
		FROM client_sessions
		WHERE tenant = ? AND realm = ? AND client_id = ?
	`

	rows, err := s.db.QueryContext(ctx, query, tenant, realm, clientID)
	if err != nil {
		return nil, fmt.Errorf("failed to list client sessions: %w", err)
	}
	defer rows.Close()

	var sessions []model.ClientSession
	for rows.Next() {
		var session model.ClientSession
		var createdStr, expireStr string
		var claimsJSON sql.NullString

		err := rows.Scan(
			&session.Tenant,
			&session.Realm,
			&session.ClientSessionID,
			&session.ClientID,
			&session.GrantType,
			&session.AccessTokenHash,
			&session.RefreshTokenHash,
			&session.AuthCodeHash,
			&session.UserID,
			&session.Scope,
			&session.LoginSessionJson,
			&session.CodeChallenge,
			&session.CodeChallengeMethod,
			&createdStr,
			&expireStr,
			&claimsJSON,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan client session: %w", err)
		}

		// Parse timestamps
		created, _ := time.Parse(time.RFC3339, createdStr)
		expire, _ := time.Parse(time.RFC3339, expireStr)

		// Convert to local time to match PostgreSQL behavior
		session.Created = created.Local()
		session.Expire = expire.Local()

		// Parse claims JSON
		if claimsJSON.Valid && claimsJSON.String != "" {
			session.Claims = make(map[string]interface{})
			if err := json.Unmarshal([]byte(claimsJSON.String), &session.Claims); err != nil {
				return nil, fmt.Errorf("failed to unmarshal claims: %w", err)
			}
		}

		sessions = append(sessions, session)
	}

	return sessions, nil
}

func (s *SQLiteClientSessionDB) ListUserClientSessions(ctx context.Context, tenant, realm, userID string) ([]model.ClientSession, error) {
	query := `
		SELECT tenant, realm, client_session_id, client_id, grant_type,
		       access_token_hash, refresh_token_hash, auth_code_hash,
		       user_id, scope, login_session_state_json, code_challenge, code_challenge_method, created, expire, claims
		FROM client_sessions
		WHERE tenant = ? AND realm = ? AND user_id = ?
	`

	rows, err := s.db.QueryContext(ctx, query, tenant, realm, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list user client sessions: %w", err)
	}
	defer rows.Close()

	var sessions []model.ClientSession
	for rows.Next() {
		var session model.ClientSession
		var createdStr, expireStr string
		var claimsJSON sql.NullString

		err := rows.Scan(
			&session.Tenant,
			&session.Realm,
			&session.ClientSessionID,
			&session.ClientID,
			&session.GrantType,
			&session.AccessTokenHash,
			&session.RefreshTokenHash,
			&session.AuthCodeHash,
			&session.UserID,
			&session.Scope,
			&session.LoginSessionJson,
			&session.CodeChallenge,
			&session.CodeChallengeMethod,
			&createdStr,
			&expireStr,
			&claimsJSON,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan client session: %w", err)
		}

		// Parse timestamps
		created, _ := time.Parse(time.RFC3339, createdStr)
		expire, _ := time.Parse(time.RFC3339, expireStr)

		// Convert to local time to match PostgreSQL behavior
		session.Created = created.Local()
		session.Expire = expire.Local()

		// Parse claims JSON
		if claimsJSON.Valid && claimsJSON.String != "" {
			session.Claims = make(map[string]interface{})
			if err := json.Unmarshal([]byte(claimsJSON.String), &session.Claims); err != nil {
				return nil, fmt.Errorf("failed to unmarshal claims: %w", err)
			}
		}

		sessions = append(sessions, session)
	}

	return sessions, nil
}

func (s *SQLiteClientSessionDB) UpdateClientSession(ctx context.Context, tenant, realm string, session *model.ClientSession) error {

	// Esnure realm and tenant are matching
	if session.Tenant != tenant || session.Realm != realm {
		return fmt.Errorf("tenant and realm do not match")
	}

	// Convert claims to JSON string for SQLite
	claimsJSON := ""
	if session.Claims != nil {
		claimsBytes, err := json.Marshal(session.Claims)
		if err != nil {
			return fmt.Errorf("failed to marshal claims: %w", err)
		}
		claimsJSON = string(claimsBytes)
	}

	query := `
		UPDATE client_sessions
		SET client_id = ?, grant_type = ?,
		    access_token_hash = ?, refresh_token_hash = ?, auth_code_hash = ?,
		    user_id = ?, scope = ?, login_session_state_json = ?, code_challenge = ?, code_challenge_method = ?,
		    created = ?, expire = ?, claims = ?
		WHERE tenant = ? AND realm = ? AND client_session_id = ?
	`

	_, err := s.db.ExecContext(ctx, query,
		session.ClientID,
		session.GrantType,
		session.AccessTokenHash,
		session.RefreshTokenHash,
		session.AuthCodeHash,
		session.UserID,
		session.Scope,
		session.LoginSessionJson,
		session.CodeChallenge,
		session.CodeChallengeMethod,
		session.Created.Format(time.RFC3339),
		session.Expire.Format(time.RFC3339),
		claimsJSON,
		session.Tenant,
		session.Realm,
		session.ClientSessionID,
	)
	if err != nil {
		return fmt.Errorf("failed to update client session: %w", err)
	}

	return nil
}

func (s *SQLiteClientSessionDB) DeleteClientSession(ctx context.Context, tenant, realm, sessionID string) error {
	query := `
		DELETE FROM client_sessions
		WHERE tenant = ? AND realm = ? AND client_session_id = ?
	`

	_, err := s.db.ExecContext(ctx, query, tenant, realm, sessionID)
	if err != nil {
		return fmt.Errorf("failed to delete client session: %w", err)
	}

	return nil
}

func (s *SQLiteClientSessionDB) DeleteExpiredClientSessions(ctx context.Context, tenant, realm string) error {
	query := `
		DELETE FROM client_sessions
		WHERE tenant = ? AND realm = ? AND expire < ?
	`

	_, err := s.db.ExecContext(ctx, query, tenant, realm, time.Now().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("failed to delete expired client sessions: %w", err)
	}

	return nil
}

func (s *SQLiteClientSessionDB) ExchangeGrant(ctx context.Context, source *model.ClientSession, tokens ...*model.ClientSession) (bool, error) {
	grant := source.GrantHash
	if source.AuthCodeHash != "" {
		grant = source.AuthCodeHash
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// The first statement is a write, taking SQLite’s writer lock.

	query, hash := "DELETE FROM client_sessions WHERE tenant = ? AND realm = ? AND client_id = ? AND refresh_token_hash = ?", source.RefreshTokenHash
	if source.AuthCodeHash != "" {
		query, hash = "DELETE FROM client_sessions WHERE tenant = ? AND realm = ? AND client_id = ? AND auth_code_hash = ?", source.AuthCodeHash
	}
	if hash == "" {
		return false, fmt.Errorf("missing grant credential")
	}
	result, err := tx.ExecContext(ctx, query, source.Tenant, source.Realm, source.ClientID, hash)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 && source.AuthCodeHash != "" {
		if _, err = tx.ExecContext(ctx, "DELETE FROM client_sessions WHERE tenant = ? AND realm = ? AND client_id = ? AND grant_hash = ? AND grant_hash <> ''", source.Tenant, source.Realm, source.ClientID, grant); err != nil {
			return false, err
		}
	}
	if n == 1 {
		for _, token := range tokens {
			token.GrantHash = grant
			if err = insertClientSession(ctx, tx, source.Tenant, source.Realm, token); err != nil {
				return false, err
			}
		}
	}
	return n == 1, tx.Commit()
}
