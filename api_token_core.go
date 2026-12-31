package kvm

// Shared appliance API token format, issuance, persistence, view filtering,
// bearer authentication, expiry and revocation. No device-control code.
import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

type APIRole string

const (
	APIRoleView    APIRole = "view"
	APIRoleControl APIRole = "control"
	APIRoleAdmin   APIRole = "admin"
	APIRoleWebUI   APIRole = "webui"
)

var apiRoleRank = map[APIRole]int{APIRoleView: 1, APIRoleControl: 2, APIRoleAdmin: 3}

func (r APIRole) allows(need APIRole) bool {
	return apiRoleRank[need] > 0 && apiRoleRank[r] >= apiRoleRank[need]
}

type APIToken struct {
	Scopes     []string   `json:"scopes,omitempty"`
	Slots      []string   `json:"slots,omitempty"`
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Role       APIRole    `json:"role"`
	Client     string     `json:"client"`
	Hash       string     `json:"hash"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

type APIAccessConfig struct {
	Enabled bool       `json:"enabled"`
	Tokens  []APIToken `json:"tokens"`
}

type APITokenInfo struct {
	Scopes     []string   `json:"scopes,omitempty"`
	Slots      []string   `json:"slots,omitempty"`
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Role       APIRole    `json:"role"`
	Client     string     `json:"client"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
}

type APIAccessState struct {
	Enabled       bool           `json:"enabled"`
	PersonControl bool           `json:"personControl"`
	Tokens        []APITokenInfo `json:"tokens"`
}

type APITokenCreated struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

const (
	apiTokenPrefix          = "jk_"
	apiTokenNameMaxLength   = 64
	apiLastUsedSaveInterval = time.Hour
	apiTokenMaxExpiryDays   = 3650
	apiErrUnauthorized      = -32001
	apiErrForbidden         = -32002
	apiErrDisabled          = -32004
)

type apiError struct {
	Status  int
	Code    int
	Message string
	Data    string
}

func (e *apiError) Error() string { return e.Message }

func hashAPIToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomHex(bytes int) (string, error) {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func replaceAPITokens(mutate func(tokens []APIToken) []APIToken) error {
	previous := config.APIAccess.Tokens
	next := mutate(append([]APIToken(nil), previous...))
	config.APIAccess.Tokens = next
	if err := apiSaveConfig(); err != nil {
		config.APIAccess.Tokens = previous
		return fmt.Errorf("failed to save API tokens: %w", err)
	}
	return nil
}

func rpcGetAPIAccess() APIAccessState {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	state := APIAccessState{
		Enabled:       config.APIAccess.Enabled,
		PersonControl: personHasControl(),
		Tokens:        make([]APITokenInfo, 0, len(config.APIAccess.Tokens)),
	}
	for _, token := range config.APIAccess.Tokens {
		info := APITokenInfo{Scopes: token.Scopes, Slots: token.Slots,
			ID:         token.ID,
			Name:       token.Name,
			Role:       token.Role,
			Client:     token.Client,
			LastUsedAt: token.LastUsedAt,
			ExpiresAt:  token.ExpiresAt,
		}
		if used, ok := apiLastUsed[token.ID]; ok {
			info.LastUsedAt = &used
		}
		state.Tokens = append(state.Tokens, info)
	}
	return state
}

func rpcSetAPIAccessEnabled(enabled bool) error {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	previous := config.APIAccess.Enabled
	config.APIAccess.Enabled = enabled
	if err := apiSaveConfig(); err != nil {
		config.APIAccess.Enabled = previous
		return fmt.Errorf("failed to save API access state: %w", err)
	}
	apiLogger.Info().Bool("enabled", enabled).Msg("API access changed")
	announceAPIAccessState()
	return nil
}

func rpcCreateAPIToken(name string, role string, client string, expiresInDays int) (*APITokenCreated, error) {
	return createTokenWithPolicy(name, role, client, expiresInDays, nil, nil)
}
func createTokenWithPolicy(name, role, client string, expiresInDays int, scopes, slots []string) (*APITokenCreated, error) {
	ensureConfigLoaded()
	name = strings.TrimSpace(name)
	if name == "" || len(name) > apiTokenNameMaxLength {
		return nil, fmt.Errorf("the token name must have 1 to %d characters", apiTokenNameMaxLength)
	}
	if apiRoleRank[APIRole(role)] == 0 {
		return nil, fmt.Errorf("unknown role: %s", role)
	}
	if len(client) > apiTokenNameMaxLength {
		return nil, errors.New("the client name is too long")
	}
	if expiresInDays < 0 || expiresInDays > apiTokenMaxExpiryDays {
		return nil, fmt.Errorf("expiresInDays must be 0 to %d", apiTokenMaxExpiryDays)
	}

	id, err := randomHex(8)
	if err != nil {
		return nil, err
	}
	secret, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	secret = apiTokenPrefix + secret

	now := apiNow().UTC()
	token := APIToken{Scopes: scopes, Slots: slots,
		ID:     id,
		Name:   name,
		Role:   APIRole(role),
		Client: client,
		Hash:   hashAPIToken(secret),
	}
	if expiresInDays > 0 {
		expires := now.Add(time.Duration(expiresInDays) * 24 * time.Hour)
		token.ExpiresAt = &expires
	}

	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()
	if err := replaceAPITokens(func(tokens []APIToken) []APIToken { return append(tokens, token) }); err != nil {
		return nil, err
	}
	apiLogger.Info().Str("token", name).Str("role", role).Msg("API token created")
	return &APITokenCreated{ID: id, Token: secret}, nil
}

func rpcRevokeAPIToken(id string) error {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	found := false
	err := replaceAPITokens(func(tokens []APIToken) []APIToken {
		kept := tokens[:0]
		for _, token := range tokens {
			if token.ID == id {
				found = true
				apiLogger.Info().Str("token", token.Name).Msg("API token revoked")
				continue
			}
			kept = append(kept, token)
		}
		return kept
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("unknown token: %s", id)
	}
	delete(apiLastUsed, id)
	return nil
}

func authenticateAPIToken(authorization string) (*APIToken, *apiError) {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	if !config.APIAccess.Enabled {
		return nil, apiDisabledError()
	}

	scheme, secret, ok := strings.Cut(authorization, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(secret) == "" {
		return nil, &apiError{Status: http.StatusUnauthorized, Code: apiErrUnauthorized, Message: "Send the token in the header: Authorization: Bearer <token>"}
	}

	hash := []byte(hashAPIToken(strings.TrimSpace(secret)))
	var match *APIToken
	for i := range config.APIAccess.Tokens {
		if subtle.ConstantTimeCompare(hash, []byte(config.APIAccess.Tokens[i].Hash)) == 1 {
			token := config.APIAccess.Tokens[i]
			match = &token
		}
	}
	if match == nil {
		return nil, apiRevokedError()
	}

	now := apiNow()
	if apiErr := apiExpiredError(match, now); apiErr != nil {
		return nil, apiErr
	}

	apiLastUsed[match.ID] = now
	if match.LastUsedAt == nil || now.Sub(*match.LastUsedAt) >= apiLastUsedSaveInterval {
		used := now.UTC()
		if err := replaceAPITokens(func(tokens []APIToken) []APIToken {
			for i := range tokens {
				if tokens[i].ID == match.ID {
					tokens[i].LastUsedAt = &used
				}
			}
			return tokens
		}); err != nil {
			apiLogger.Warn().Err(err).Msg("failed to save the last use of an API token")
		}
	}
	return match, nil
}

func apiDisabledError() *apiError {
	return &apiError{Status: http.StatusForbidden, Code: apiErrDisabled, Message: "API access is off. A person must turn it on in the JetKVM settings."}
}

func apiRevokedError() *apiError {
	return &apiError{Status: http.StatusUnauthorized, Code: apiErrUnauthorized, Message: "The token is not valid. It was revoked or it never existed."}
}

func apiExpiredError(token *APIToken, now time.Time) *apiError {
	if token.ExpiresAt == nil || now.Before(*token.ExpiresAt) {
		return nil
	}
	return &apiError{Status: http.StatusUnauthorized, Code: apiErrUnauthorized, Message: fmt.Sprintf("The token %q expired on %s. A person must create a new token in the JetKVM settings.", token.Name, token.ExpiresAt.UTC().Format(time.DateOnly))}
}

func apiAccessError(token *APIToken) *apiError {
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()
	if !config.APIAccess.Enabled {
		return apiDisabledError()
	}
	index := slices.IndexFunc(config.APIAccess.Tokens, func(t APIToken) bool { return t.ID == token.ID })
	if index < 0 {
		return apiRevokedError()
	}
	return apiExpiredError(&config.APIAccess.Tokens[index], apiNow())
}
