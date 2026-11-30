package oidc

import (
	"crypto/rsa"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ether/etherpad-go/assets/login"
	"github.com/ether/etherpad-go/lib/accounts"
	"github.com/ether/etherpad-go/lib/api/constants"
	"github.com/ether/etherpad-go/lib/db"
	"github.com/ether/etherpad-go/lib/settings"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/zitadel/oidc/v3/pkg/op"
)

// Endpoint paths, relative to the issuer. They are the ones the fosite based
// provider used, so clients keep working.
const (
	authPath       = "/oauth2/auth"
	tokenPath      = "/oauth2/token"
	introspectPath = "/oauth2/introspect"
	revokePath     = "/oauth2/revoke"
	userinfoPath   = "/oauth2/userinfo"
	logoutPath     = "/oauth2/logout"
	jwksPath       = "/.well-known/jwks.json"
	discoveryPath  = "/.well-known/openid-configuration"
	callbackPath   = authPath + "/callback"
)

// Authenticator is Etherpad's OpenID Connect provider, built on
// github.com/zitadel/oidc. Users log in on Etherpad's own login page with
// their accounts (lib/accounts).
type Authenticator struct {
	provider          *op.Provider
	storage           *Storage
	privateKey        *rsa.PrivateKey
	issuer            string
	retrievedSettings *settings.Settings
}

func issuerOf(s *settings.Settings) string {
	if s.SSO == nil || s.SSO.Issuer == "" {
		return "http://localhost:" + s.Port
	}
	return strings.TrimRight(s.SSO.Issuer, "/")
}

func NewAuthenticator(retrievedSettings *settings.Settings, persistence db.DataStore) *Authenticator {
	a, err := newAuthenticator(retrievedSettings, persistence)
	if err != nil {
		log.Fatalf("Error setting up the OpenID Connect provider: %v", err)
	}
	return a
}

func newAuthenticator(retrievedSettings *settings.Settings, persistence db.DataStore) (*Authenticator, error) {
	clients := make(map[string]*Client)
	if retrievedSettings.SSO != nil {
		for _, sso := range retrievedSettings.SSO.Clients {
			c, err := newClient(sso)
			if err != nil {
				return nil, fmt.Errorf("SSO client %s: %w", sso.ClientId, err)
			}
			clients[sso.ClientId] = c
		}
	}

	acc := accounts.For(persistence)
	if err := acc.Ensure(retrievedSettings, nil); err != nil {
		return nil, fmt.Errorf("setting up the accounts: %w", err)
	}

	privateKey, err := loadOrCreateSigningKey(persistence)
	if err != nil {
		return nil, fmt.Errorf("loading the signing key: %w", err)
	}
	cryptoKey, err := loadOrCreateCryptoKey(persistence)
	if err != nil {
		return nil, fmt.Errorf("loading the token key: %w", err)
	}
	// State of the former fosite provider; its tokens are no longer valid.
	_ = persistence.DeleteOIDCStorageValue(legacyStateStorageKey)

	issuer := issuerOf(retrievedSettings)
	allowPadCallback(clients, retrievedSettings, issuer)
	storage := newStorage(persistence, clients, acc, privateKey)

	config := &op.Config{
		CryptoKey:                cryptoKey,
		CodeMethodS256:           true,
		AuthMethodPost:           true,
		AuthMethodPrivateKeyJWT:  false,
		GrantTypeRefreshToken:    true,
		RequestObjectSupported:   false,
		DefaultLogoutRedirectURI: "/",
	}
	// The endpoints are served at the root of the server, also when the
	// issuer has a path (e.g. "http://localhost:9001/oauth2"), so their
	// absolute URLs are built from the issuer's origin.
	origin := originOf(issuer)
	endpoint := func(path string) *op.Endpoint {
		return op.NewEndpointWithURL(strings.TrimPrefix(path, "/"), origin+path)
	}
	opts := []op.Option{
		op.WithCustomAuthEndpoint(endpoint(authPath)),
		op.WithCustomTokenEndpoint(endpoint(tokenPath)),
		op.WithCustomIntrospectionEndpoint(endpoint(introspectPath)),
		op.WithCustomRevocationEndpoint(endpoint(revokePath)),
		op.WithCustomUserinfoEndpoint(endpoint(userinfoPath)),
		op.WithCustomEndSessionEndpoint(endpoint(logoutPath)),
		op.WithCustomKeysEndpoint(endpoint(jwksPath)),
		// CORS is configured on the Fiber app (see Init).
		op.WithCORSOptions(nil),
		op.WithLogger(slog.Default().With("component", "oidc")),
	}
	if strings.HasPrefix(issuer, "http://") {
		opts = append(opts, op.WithAllowInsecure())
	}
	provider, err := op.NewOpenIDProvider(issuer, config, storage, opts...)
	if err != nil {
		return nil, err
	}

	return &Authenticator{
		provider:          provider,
		storage:           storage,
		privateKey:        privateKey,
		issuer:            issuer,
		retrievedSettings: retrievedSettings,
	}, nil
}

// originOf returns scheme://host of the issuer.
func originOf(issuer string) string {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return issuer
	}
	return u.Scheme + "://" + u.Host
}

// discoveryPaths are where the discovery document is served: at the root
// and, as OpenID Connect Discovery requires, below the issuer's path.
func (a *Authenticator) discoveryPaths() []string {
	paths := []string{discoveryPath}
	if u, err := url.Parse(a.issuer); err == nil && strings.Trim(u.Path, "/") != "" {
		paths = append(paths, strings.TrimRight(u.Path, "/")+discoveryPath)
	}
	return paths
}

// Handler serves the OpenID Connect endpoints.
func (a *Authenticator) Handler() http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, asMetadataPath) || strings.HasSuffix(req.URL.Path, discoveryPath) {
			a.serveMetadata(rw, req)
			return
		}
		if req.URL.Path == authPath && !a.checkMCPAuthRequest(rw, req) {
			return
		}
		a.provider.ServeHTTP(rw, req)
	})
}

// Paths lists every path Handler serves.
func (a *Authenticator) Paths() []string {
	return append(append(a.discoveryPaths(), a.asMetadataPaths()...), a.endpointPaths()...)
}

// endpointPaths are the provider's own endpoints.
func (a *Authenticator) endpointPaths() []string {
	return []string{jwksPath, authPath, callbackPath, tokenPath, introspectPath, revokePath, userinfoPath, logoutPath}
}

// Stop is kept for the server's shutdown sequence; nothing runs in the
// background anymore.
func (a *Authenticator) Stop() {}

// ValidateAdminToken checks an ID token issued by this provider for the
// admin client and reports whether it belongs to an admin.
func (a *Authenticator) ValidateAdminToken(tokenString string, adminClient *settings.SSOClient) (bool, error) {
	if _, err := a.AdminAccount(tokenString, adminClient); err != nil {
		return false, err
	}
	return true, nil
}

// AdminAccount checks an admin token like ValidateAdminToken and returns
// the id of the account it was issued to.
func (a *Authenticator) AdminAccount(tokenString string, adminClient *settings.SSOClient) (string, error) {
	fail := func(err error) (string, error) { return "", err }
	token, err := jwt.ParseSigned(tokenString, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return fail(fmt.Errorf("token validation failed: %w", err))
	}
	var claims jwt.Claims
	var extra struct {
		Roles []accounts.RoleRef `json:"roles"`
	}
	if err := token.Claims(&a.privateKey.PublicKey, &claims, &extra); err != nil {
		return fail(fmt.Errorf("token validation failed: %w", err))
	}
	if claims.Expiry == nil {
		return fail(errors.New("missing exp claim"))
	}
	if claims.Expiry.Time().Before(time.Now()) {
		return fail(errors.New("token expired"))
	}
	if len(claims.Audience) == 0 {
		return fail(errors.New("missing aud claim"))
	}
	if !slices.Contains([]string(claims.Audience), adminClient.ClientId) {
		return fail(errors.New("invalid audience"))
	}
	if claims.Issuer != a.issuer {
		return fail(errors.New("invalid issuer"))
	}
	// The rights come from the roles in the token; that the account is
	// still active is checked here, so disabling it takes effect at once.
	if a.storage.activePerson(claims.Subject) == nil {
		return fail(errors.New("the account is disabled or gone"))
	}
	g, err := a.storage.accounts.GrantsFromRefs(extra.Roles)
	if err != nil {
		return "", err
	}
	if !g.IsAdmin() {
		return fail(errors.New("missing admin role"))
	}
	return claims.Subject, nil
}

// LoginHandler is the login page the provider redirects auth requests to.
// GET shows the form, POST checks the credentials and hands the auth request
// back to the provider, which redirects to the client with a code.
func (a *Authenticator) LoginHandler(rw http.ResponseWriter, req *http.Request) {
	if err := req.ParseForm(); err != nil {
		http.Error(rw, "invalid request", http.StatusBadRequest)
		return
	}
	id := req.Form.Get("authRequestID")
	ar, err := a.storage.getAuthRequest(id)
	if err != nil {
		http.Error(rw, "The login request is invalid or has expired. Please start the login again.", http.StatusBadRequest)
		return
	}

	if req.Method != http.MethodPost {
		a.renderLogin(rw, req, ar, false, nil)
		return
	}
	// The consent of a person who logged in for an MCP client.
	if req.PostForm.Get("consent_token") != "" {
		a.consent(rw, req, ar)
		return
	}

	if ar.IsDone {
		// Logged in already: the request takes no further credentials or
		// passwords.
		http.Error(rw, "The login request is invalid or has expired. Please start the login again.", http.StatusBadRequest)
		return
	}
	// The second step of a login with a password that must be changed.
	if ar.PasswordChangeFor != "" {
		a.changePassword(rw, req, ar)
		return
	}

	username := req.PostForm.Get("username")
	account, err := a.storage.login(username, req.PostForm.Get("password"))
	if err != nil {
		time.Sleep(500 * time.Millisecond)
		t := a.texts(req)
		msg := t.Get("login.error.invalid")
		if errors.Is(err, accounts.ErrLocked) {
			msg = t.Get("login.error.locked")
		}
		a.renderLogin(rw, req, ar, true, &msg)
		return
	}
	if account.MustChangePassword {
		token, err := a.storage.awaitPasswordChange(ar.ID, account.ID)
		if err != nil {
			http.Error(rw, "The login request is invalid or has expired. Please start the login again.", http.StatusBadRequest)
			return
		}
		a.renderChangePassword(rw, req, ar, account.Username, token, nil)
		return
	}
	a.finish(rw, req, ar, account.ID)
}

func (a *Authenticator) complete(rw http.ResponseWriter, req *http.Request, ar *authRequest, accountID string) {
	if err := a.storage.completeAuthRequest(ar.ID, accountID); err != nil {
		http.Error(rw, "The login request is invalid or has expired. Please start the login again.", http.StatusBadRequest)
		return
	}
	http.Redirect(rw, req, callbackPath+"?id="+url.QueryEscape(ar.ID), http.StatusFound)
}

// changePassword takes the new password of an account that must change
// it, then completes the login.
func (a *Authenticator) changePassword(rw http.ResponseWriter, req *http.Request, ar *authRequest) {
	token := req.PostForm.Get("change_token")
	account := a.storage.activePerson(ar.PasswordChangeFor)
	if account == nil || !passwordChangeAllowed(ar, token) {
		http.Error(rw, "The login request is invalid or has expired. Please start the login again.", http.StatusBadRequest)
		return
	}
	newPassword := req.PostForm.Get("new_password")
	if newPassword != req.PostForm.Get("new_password_repeat") {
		msg := a.texts(req).Get("login.changePassword.mismatch")
		a.renderChangePassword(rw, req, ar, account.Username, token, &msg)
		return
	}
	// Compared with the hash directly: not a login attempt, so it never
	// counts as a failed one.
	if a.storage.accounts.PasswordMatches(account, newPassword) {
		msg := a.texts(req).Get("login.changePassword.same")
		a.renderChangePassword(rw, req, ar, account.Username, token, &msg)
		return
	}
	self := accounts.Actor{ID: account.ID}
	if err := a.storage.accounts.SetPassword(self, account.ID, newPassword, false); err != nil {
		t := a.texts(req)
		msg := t.Get("login.changePassword.failed")
		if errors.Is(err, accounts.ErrPasswordTooShort) {
			msg = t.Get("login.changePassword.tooShort", strconv.Itoa(accounts.MinPasswordLength))
		}
		a.renderChangePassword(rw, req, ar, account.Username, token, &msg)
		return
	}
	a.finish(rw, req, ar, account.ID)
}

func (a *Authenticator) renderChangePassword(rw http.ResponseWriter, req *http.Request, ar *authRequest, username, token string, errorMessage *string) {
	var client settings.SSOClient
	if c, ok := a.storage.client(ar.ClientID); ok {
		client = c.settings
	}
	params := url.Values{"authRequestID": {ar.ID}, "change_token": {token}}
	rw.Header().Set("Content-Type", constants.ContentTypeHTML)
	if err := login.ChangePassword(a.texts(req), client, a.title(), username, params, errorMessage).Render(req.Context(), rw); err != nil {
		http.Error(rw, "rendering the login page failed", http.StatusInternalServerError)
	}
}

func (a *Authenticator) renderLogin(rw http.ResponseWriter, req *http.Request, ar *authRequest, resetPKCE bool, errorMessage *string) {
	var client settings.SSOClient
	if c, ok := a.storage.client(ar.ClientID); ok {
		client = c.settings
	}
	params := url.Values{"authRequestID": {ar.ID}}
	rw.Header().Set("Content-Type", constants.ContentTypeHTML)
	if err := login.Login(a.texts(req), client, a.title(), ar.Scopes, params, resetPKCE, errorMessage).Render(req.Context(), rw); err != nil {
		http.Error(rw, "rendering the login page failed", http.StatusInternalServerError)
	}
}

// ValidateServiceToken reports whether token is an access token a
// configured client got with the client_credentials grant. etherpad-lite
// accepts such tokens for its HTTP API (/api); /admin/api takes admin
// tokens only. A token issued to a user is never one, even when the user
// is named like a client.
func (a *Authenticator) ValidateServiceToken(token string) bool {
	if token == "" || a.provider == nil {
		return false
	}
	// Opaque access tokens are "<token id>:<subject>", encrypted by the
	// provider (op.CreateBearerToken).
	plain, err := a.provider.Crypto().Decrypt(token)
	if err != nil {
		return false
	}
	id, subject, found := strings.Cut(plain, ":")
	if !found {
		return false
	}
	t, err := a.storage.getAccessToken(id)
	if err != nil || t.Subject != subject {
		return false
	}
	c, ok := a.storage.clients[t.ClientID]
	if !ok || !c.confidential {
		return false
	}
	if acc, err := a.storage.accounts.Account(t.Subject); err != nil || acc != nil {
		return false
	}
	return t.Subject == t.ClientID && t.RefreshTokenID == ""
}
