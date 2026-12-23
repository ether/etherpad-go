package db

import (
	"time"

	"github.com/ether/etherpad-go/lib/models/db"
	session2 "github.com/ether/etherpad-go/lib/models/session"
)

type OAuthTokenRow struct {
	Signature     string
	ClientID      string
	RequestID     string
	Scopes        string
	GrantedScopes string
	FormData      string
	SessionData   string
	Active        bool
	RequestedAt   time.Time
	ExpiresAt     time.Time
}

type OAuthRefreshTokenRow struct {
	OAuthTokenRow
	AccessTokenSignature string
}

type PadMethods interface {
	DoesPadExist(padID string) (*bool, error)
	RemovePad(padID string) error
	CreatePad(padID string, padDB db.PadDB) error
	GetPadIds() (*[]string, error)
	SaveRevision(padId string, rev int, changeset string, text db.AText, pool db.RevPool, authorId *string, timestamp int64) error
	GetRevision(padId string, rev int) (*db.PadSingleRevision, error)
	RemoveRevisionsOfPad(padId string) error
	// ReplaceRevisions swaps the pad's whole revision history and its row
	// in one transaction: afterwards the pad has exactly revisions (numbered
	// from 0) and the row pad; on any error nothing changed. Used by
	// revision compaction, which must never leave a pad half rewritten.
	ReplaceRevisions(padId string, pad db.PadDB, revisions []db.PadSingleRevision) error
	GetRevisions(padId string, startRev int, endRev int) (*[]db.PadSingleRevision, error)
	GetPad(padID string) (*db.PadDB, error)
	GetReadonlyPad(padId string) (*string, error)
	SetReadOnlyId(padId string, readOnlyId string) error
	GetPadByReadOnlyId(id string) (*string, error)
	SaveChatHeadOfPad(padId string, head int) error
	QueryPad(offset int, limit int, sortBy string, ascending bool, pattern string) (*db.PadDBSearchResult, error)
}

type AuthorMethods interface {
	GetAuthor(author string) (*db.AuthorDB, error)
	GetPadIdsOfAuthor(authorId string) (*[]string, error)
	GetAuthorByToken(token string) (*string, error)
	SetAuthorByToken(token string, author string) error
	SaveAuthor(author db.AuthorDB) error
	SaveAuthorName(authorId string, authorName string) error
	SaveAuthorColor(authorId string, authorColor string) error
	GetAuthors(ids []string) (*[]db.AuthorDB, error)
	// RemoveTokenOfAuthor severs the token binding that links a person to the
	// given author id (GDPR erasure). It is a no-op if the author does not
	// exist or has no token.
	RemoveTokenOfAuthor(authorId string) error
}

type SessionMethods interface {
	GetSessionById(sessionID string) (*session2.Session, error)
	SetSessionById(sessionID string, session session2.Session) error
	RemoveSessionById(sessionID string) error
}

type GroupMethods interface {
	GetGroup(groupId string) (*string, error)
	GetGroups() (*[]string, error)
	SaveGroup(groupId string) error
	RemoveGroup(groupId string) error
}

type ChatMethods interface {
	RemoveChat(padId string) error
	SaveChatMessage(padId string, head int, authorId *string, timestamp int64, text string) error
	GetChatsOfPad(padId string, start int, end int) (*[]db.ChatMessageDBWithDisplayName, error)
	GetAuthorIdsOfPadChats(id string) (*[]string, error)
	// ClearChatAuthorship nulls the authorship of all chat messages posted by
	// the given author while preserving the messages themselves (GDPR erasure).
	ClearChatAuthorship(authorId string) error
}

type ServerMethods interface {
	GetServerVersion() (*db.ServerVersion, error)
	SaveServerVersion(version string) error
}

type OIDCMethods interface {
	// Existing key-value methods (keep for signing key storage)
	GetOIDCStorageValue(key string) (*string, error)
	SetOIDCStorageValue(key string, payload string) error
	// AddOIDCStorageValue stores payload under key only if the key is
	// unused, and returns the stored payload: the first writer's, when
	// several write at once.
	AddOIDCStorageValue(key string, payload string) (string, error)
	DeleteOIDCStorageValue(key string) error

	// Access tokens
	CreateAccessToken(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, requestedAt, expiresAt time.Time) error
	GetAccessToken(signature string) (*OAuthTokenRow, error)
	DeleteAccessToken(signature string) error
	DeleteAccessTokensByRequestID(requestID string) error

	// Refresh tokens
	CreateRefreshToken(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, active bool, accessTokenSignature string, requestedAt, expiresAt time.Time) error
	GetRefreshToken(signature string) (*OAuthRefreshTokenRow, error)
	DeleteRefreshToken(signature string) error
	RevokeRefreshToken(signature string) error
	RevokeRefreshTokensByRequestID(requestID string) error

	// Auth codes
	CreateAuthCode(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, requestedAt, expiresAt time.Time) error
	GetAuthCode(signature string) (*OAuthTokenRow, error)
	InvalidateAuthCode(signature string) error
	// ConsumeAuthCode deactivates an active code; true only for the one
	// call that did, so a code is used once also when callers race.
	ConsumeAuthCode(signature string) (bool, error)

	// PKCE
	CreatePKCE(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, requestedAt, expiresAt time.Time) error
	GetPKCE(signature string) (*OAuthTokenRow, error)
	DeletePKCE(signature string) error

	// OIDC Sessions
	CreateOIDCSession(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, requestedAt, expiresAt time.Time) error
	GetOIDCSession(signature string) (*OAuthTokenRow, error)
	DeleteOIDCSession(signature string) error
}

// SecretMethods back the SecretRotator. Each published parameter set is
// addressed by a random id within a rotator namespace (prefix), allowing
// several rotators (and several Etherpad instances) to coexist in one table.
type SecretMethods interface {
	// SaveSecretParams upserts one published parameter set.
	SaveSecretParams(id string, prefix string, payload string) error
	// ListSecretParams returns all parameter sets for the given prefix as a
	// map of id -> payload.
	ListSecretParams(prefix string) (map[string]string, error)
	// DeleteSecretParams removes a single parameter set by id.
	DeleteSecretParams(id string) error
}

// DocLogMethods persist op-log documents - sheets and presentations: a
// snapshot plus the log of the ops that built it, keyed by pad id (tables
// doc_snapshot and doc_op). A pad has one document type, so its id names at
// most one such document.
type DocLogMethods interface {
	SaveDocSnapshot(padId string, head int, snapshot string) error
	GetDocSnapshot(padId string) (*db.DocSnapshotDB, error)
	DoesDocExist(padId string) (*bool, error)
	RemoveDoc(padId string) error
	// SaveDocOp stores op as revision rev. Ops are write-once: if rev is
	// taken (another instance stored it first) it returns ErrConflict.
	SaveDocOp(padId string, rev int, op string, authorId *string, timestamp int64) error
	// GetDocVersion returns what the stored document is at, without its
	// snapshot.
	GetDocVersion(padId string) (*DocVersion, error)
	// ResetDoc replaces the document: it removes the ops, stores snapshot
	// at head 0 and starts a new epoch, all or nothing. snapshot is also
	// kept as the op row at rev 0, the base the history starts from.
	ResetDoc(padId string, snapshot string) error
	GetDocOps(padId string, startRev int, endRev int) (*[]db.DocOpDB, error)
	// GetDocOpInfo is GetDocOps without the ops themselves (Op is
	// empty): revision, author and time, for the version history.
	GetDocOpInfo(padId string, startRev int, endRev int) (*[]db.DocOpDB, error)
	RemoveDocOps(padId string) error
}

type DataStore interface {
	PadMethods
	AuthorMethods
	SessionMethods
	GroupMethods
	ChatMethods
	ServerMethods
	OIDCMethods
	SecretMethods
	DocLogMethods
	SlidesAssetMethods
	ConsistencyMethods
	ClusterMethods
	APIKeyMethods
	AccountMethods
	TokenMethods
	InstanceFlagMethods
	PadListingMethods
	AuthorPrivacyMethods
	PadHeadMethods
	LeaderMethods
	Close() error
	Ping() error
}
