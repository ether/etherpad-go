package db

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ether/etherpad-go/lib/models/db"
	session2 "github.com/ether/etherpad-go/lib/models/session"
)

type MemoryDataStore struct {
	// padLocks backs LockPadsExclusive.
	padLocks *processLocks
	// leaders backs TryLeadership.
	leaders *leaderSet
	// clusterNodes backs ClusterMethods (guarded by mu).
	clusterNodes map[string]ClusterNode
	// apiKeys backs APIKeyMethods (guarded by mu).
	apiKeys map[string]APIKey
	// acc backs AccountMethods (guarded by mu).
	acc *memAccounts
	// tokens backs TokenMethods (guarded by mu).
	tokens map[string]Token
	// flags backs InstanceFlagMethods (guarded by mu).
	flags map[string]string

	// mu guards every map below. The store is shared by all request and
	// websocket goroutines (and is the default datastore), so unguarded map
	// access could abort the whole process with "concurrent map writes".
	mu sync.Mutex

	padStore     map[string]db.PadDB
	padRevisions map[string]map[int]db.PadSingleRevision
	// maxRev and maxChat hold each pad's highest revision and chat
	// message number, so GetPadVersion, called on every pad lock, does not
	// scan revisions or the chat messages of all pads.
	maxRev        map[string]int
	maxChat       map[string]int
	authorStore   map[string]db.AuthorDB
	chatPads      map[string]db.ChatMessageDB
	sessionStore  map[string]session2.Session
	groupStore    map[string]string
	serverVersion *db.ServerVersion
	oidcStorage   map[string]string
	secretParams  map[string]memorySecretRow
	docSnapshots  map[string]db.DocSnapshotDB
	slidesAssets  map[string]map[string]db.SlidesAssetDB // pad id, hash
	docOps        map[string]map[int]db.DocOpDB
	docEpoch      map[string]int
	// authorExtra and tokenTransfers: author_privacy.go.
	authorExtra    map[string]memoryAuthorExtra
	tokenTransfers map[string]TokenTransfer

	// oauth token tables
	oauthAccessTokens  map[string]OAuthTokenRow
	oauthRefreshTokens map[string]OAuthRefreshTokenRow
	oauthAuthCodes     map[string]OAuthTokenRow
	oauthPKCE          map[string]OAuthTokenRow
	oauthOIDCSessions  map[string]OAuthTokenRow
}

func (m *MemoryDataStore) Ping() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return nil
}

func (m *MemoryDataStore) GetAuthors(ids []string) (*[]db.AuthorDB, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var authors []db.AuthorDB
	for _, id := range ids {
		// Unknown ids are skipped, as the SQL stores do (WHERE id IN ...).
		if author, ok := m.authorStore[id]; ok {
			authors = append(authors, author)
		}
	}
	return &authors, nil
}

// ============== PAD METHODS ==============

func (m *MemoryDataStore) CreatePad(padID string, padDB db.PadDB) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()

	existing, exists := m.padStore[padID]
	var nowTime = time.Now()
	if exists {
		padDB.CreatedAt = existing.CreatedAt
		padDB.UpdatedAt = &nowTime
		// Like the SQL stores: settings change only through SetPadSettings.
		padDB.Settings = existing.Settings
	} else {
		// New pad
		padDB.CreatedAt = now
		padDB.UpdatedAt = &nowTime
		padDB.ID = padID
		m.padRevisions[padID] = make(map[int]db.PadSingleRevision)
		delete(m.maxRev, padID)
	}

	m.padStore[padID] = padDB
	return nil
}

func (m *MemoryDataStore) GetPad(padID string) (*db.PadDB, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	pad, ok := m.padStore[padID]
	if !ok {
		return nil, errors.New(PadDoesNotExistError)
	}
	return &pad, nil
}

func (m *MemoryDataStore) DoesPadExist(padID string) (*bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.padStore[padID]
	return &ok, nil
}

func (m *MemoryDataStore) RemovePad(padID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.padStore, padID)
	delete(m.padRevisions, padID)
	delete(m.maxRev, padID)
	// As the SQL stores' foreign keys do.
	delete(m.slidesAssets, padID)
	delete(m.docSnapshots, padID)
	delete(m.docOps, padID)
	delete(m.docEpoch, padID)
	return nil
}

func (m *MemoryDataStore) GetPadIds() (*[]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var padIds []string
	for k := range m.padStore {
		padIds = append(padIds, k)
	}
	return &padIds, nil
}

func (m *MemoryDataStore) SaveChatHeadOfPad(padId string, head int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	pad, ok := m.padStore[padId]
	if !ok {
		return errors.New(PadDoesNotExistError)
	}
	nowTime := time.Now()
	pad.ChatHead = head
	pad.UpdatedAt = &nowTime
	m.padStore[padId] = pad
	return nil
}

// ============== READONLY METHODS (simplified) ==============

func (m *MemoryDataStore) GetReadonlyPad(padId string) (*string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	pad, ok := m.padStore[padId]
	if !ok {
		return nil, errors.New(PadDoesNotExistError)
	}

	if pad.ReadOnlyId == nil {
		return nil, errors.New(PadReadOnlyIdNotFoundError)
	}

	return pad.ReadOnlyId, nil
}

func (m *MemoryDataStore) SetReadOnlyId(padId string, readonlyId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	pad, ok := m.padStore[padId]
	if !ok {
		return errors.New(PadDoesNotExistError)
	}

	pad.ReadOnlyId = &readonlyId
	UpdatedNow := time.Now()
	pad.UpdatedAt = &UpdatedNow
	m.padStore[padId] = pad
	return nil
}

func (m *MemoryDataStore) GetPadByReadOnlyId(readonlyId string) (*string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for padId, pad := range m.padStore {
		if pad.ReadOnlyId != nil && *pad.ReadOnlyId == readonlyId {
			return &padId, nil
		}
	}
	return nil, nil
}

// Deprecated: Use SetReadOnlyId instead
func (m *MemoryDataStore) CreatePad2ReadOnly(padId string, readonlyId string) error {
	return m.SetReadOnlyId(padId, readonlyId)
}

// Deprecated: Use SetReadOnlyId instead - readonly2pad is derived from pad store
func (m *MemoryDataStore) CreateReadOnly2Pad(padId string, readonlyId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return nil // No-op, data is in pad store
}

// Deprecated: Handled by RemovePad
func (m *MemoryDataStore) RemovePad2ReadOnly(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return nil // No-op, readonly_id is deleted with pad
}

// Deprecated: Handled by RemovePad
func (m *MemoryDataStore) RemoveReadOnly2Pad(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return nil // No-op
}

// Deprecated: Use GetPadByReadOnlyId instead
func (m *MemoryDataStore) GetReadOnly2Pad(id string) (*string, error) {
	return m.GetPadByReadOnlyId(id)
}

// ============== AUTHOR METHODS ==============

func (m *MemoryDataStore) SaveAuthor(author db.AuthorDB) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if author.ID == "" {
		return errors.New("author ID is empty")
	}

	now := time.Now()
	existing, exists := m.authorStore[author.ID]

	if exists {
		// Preserve token if not provided
		if author.Token == nil && existing.Token != nil {
			author.Token = existing.Token
		}
		author.CreatedAt = existing.CreatedAt
	} else {
		author.CreatedAt = now
	}

	m.authorStore[author.ID] = author
	return nil
}

func (m *MemoryDataStore) GetPadIdsOfAuthor(authorId string) (*[]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	padIDSet := make(map[string]struct{})
	for padId, revisions := range m.padRevisions {
		for _, rev := range revisions {
			if rev.AuthorId != nil && *rev.AuthorId == authorId {
				padIDSet[padId] = struct{}{}
			}
		}
	}
	var padIDs []string
	for padID := range padIDSet {
		padIDs = append(padIDs, padID)
	}
	return &padIDs, nil
}

func (m *MemoryDataStore) GetAuthor(authorId string) (*db.AuthorDB, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	retrievedAuthor, ok := m.authorStore[authorId]
	if !ok {
		return nil, errors.New(AuthorNotFoundError)
	}

	// Build PadIDs from revisions
	padIDs := make(map[string]struct{})
	for padId, revisions := range m.padRevisions {
		for _, rev := range revisions {
			if rev.AuthorId != nil && *rev.AuthorId == authorId {
				padIDs[padId] = struct{}{}
				break
			}
		}
	}
	return &retrievedAuthor, nil
}

func (m *MemoryDataStore) SetAuthorByToken(token string, authorId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Check if author exists
	author, exists := m.authorStore[authorId]
	if exists {
		author.Token = &token
		m.authorStore[authorId] = author
		return nil
	}

	// Create new author with token
	m.authorStore[authorId] = db.AuthorDB{
		ID:        authorId,
		Token:     &token,
		ColorId:   "",
		Timestamp: 0,
		CreatedAt: time.Now(),
	}
	return nil
}

func (m *MemoryDataStore) GetAuthorByToken(token string) (*string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for id, author := range m.authorStore {
		if author.Token != nil && *author.Token == token {
			return &id, nil
		}
	}
	return nil, errors.New(AuthorNotFoundError)
}

func (m *MemoryDataStore) SaveAuthorName(authorId string, authorName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if authorId == "" {
		return errors.New("authorId is empty")
	}

	retrievedAuthor, ok := m.authorStore[authorId]
	if !ok {
		return errors.New("author not found")
	}

	retrievedAuthor.Name = &authorName
	m.authorStore[authorId] = retrievedAuthor
	return nil
}

func (m *MemoryDataStore) SaveAuthorColor(authorId string, authorColor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if authorId == "" {
		return errors.New("authorId is empty")
	}

	retrievedAuthor, ok := m.authorStore[authorId]
	if !ok {
		return errors.New("author not found")
	}

	retrievedAuthor.ColorId = authorColor
	m.authorStore[authorId] = retrievedAuthor
	return nil
}

func (m *MemoryDataStore) RemoveTokenOfAuthor(authorId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	retrievedAuthor, ok := m.authorStore[authorId]
	if !ok {
		return nil
	}

	retrievedAuthor.Token = nil
	m.authorStore[authorId] = retrievedAuthor
	return nil
}

// ============== REVISION METHODS ==============

func (m *MemoryDataStore) SaveRevision(
	padId string,
	rev int,
	changeset string,
	text db.AText,
	pool db.RevPool,
	authorId *string,
	timestamp int64,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.padStore[padId]
	if !ok {
		return errors.New(PadDoesNotExistError)
	}

	if m.padRevisions[padId] == nil {
		m.padRevisions[padId] = make(map[int]db.PadSingleRevision)
	}

	// Revisions are write-once; a taken number is a conflict.
	if _, exists := m.padRevisions[padId][rev]; exists {
		return ErrConflict
	}

	m.padRevisions[padId][rev] = db.PadSingleRevision{
		PadId:     padId,
		RevNum:    rev,
		Changeset: changeset,
		AText:     text,
		AuthorId:  copyStringPtr(authorId),
		Timestamp: timestamp,
		Pool:      &pool,
	}
	if cur, ok := m.maxRev[padId]; !ok || rev > cur {
		m.maxRev[padId] = rev
	}

	return nil
}

func (m *MemoryDataStore) GetRevision(padId string, rev int) (*db.PadSingleRevision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.padStore[padId]
	if !ok {
		return nil, errors.New(PadDoesNotExistError)
	}

	if m.padRevisions[padId] == nil {
		return nil, errors.New(PadRevisionNotFoundError)
	}

	revisionFromPad, ok := m.padRevisions[padId][rev]
	if !ok {
		return nil, errors.New(PadRevisionNotFoundError)
	}

	return &db.PadSingleRevision{
		PadId:     padId,
		RevNum:    rev,
		Pool:      revisionFromPad.Pool,
		Changeset: revisionFromPad.Changeset,
		AText:     revisionFromPad.AText,
		AuthorId:  revisionFromPad.AuthorId,
		Timestamp: revisionFromPad.Timestamp,
	}, nil
}

func (m *MemoryDataStore) GetRevisions(padId string, startRev int, endRev int) (*[]db.PadSingleRevision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.padStore[padId]
	if !ok {
		return nil, errors.New(PadDoesNotExistError)
	}

	revisions, ok := m.padRevisions[padId]
	revisionsToReturn := make([]db.PadSingleRevision, 0)

	if !ok {
		return nil, errors.New(PadRevisionNotFoundError)
	}

	for rev := startRev; rev <= endRev; rev++ {
		revisionFromPad, ok := revisions[rev]
		if !ok {
			return nil, errors.New(PadRevisionNotFoundError)
		}

		revisionsToReturn = append(revisionsToReturn, db.PadSingleRevision{
			PadId:     padId,
			RevNum:    rev,
			Pool:      revisionFromPad.Pool,
			Changeset: revisionFromPad.Changeset,
			AText:     revisionFromPad.AText,
			AuthorId:  revisionFromPad.AuthorId,
			Timestamp: revisionFromPad.Timestamp,
		})
	}

	if len(revisionsToReturn) != (endRev - startRev + 1) {
		return nil, errors.New(PadRevisionNotFoundError)
	}

	return &revisionsToReturn, nil
}

func (m *MemoryDataStore) RemoveRevisionsOfPad(padId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.padStore[padId]
	if !ok {
		return errors.New(PadDoesNotExistError)
	}

	m.padRevisions[padId] = make(map[int]db.PadSingleRevision)
	delete(m.maxRev, padId)
	return nil
}

// ============== CHAT METHODS ==============

func calcChatMessageKey(padId string, head int) string {
	return padId + ":" + strconv.Itoa(head)
}

func (m *MemoryDataStore) SaveChatMessage(
	padId string,
	head int,
	authorId *string,
	timestamp int64,
	text string,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := calcChatMessageKey(padId, head)

	// Chat messages are write-once; a taken number is a conflict.
	if _, exists := m.chatPads[key]; exists {
		return ErrConflict
	}

	if cur, ok := m.maxChat[padId]; !ok || head > cur {
		m.maxChat[padId] = head
	}
	m.chatPads[key] = db.ChatMessageDB{
		PadId:    padId,
		Head:     head,
		AuthorId: copyStringPtr(authorId),
		Time:     &timestamp,
		Message:  text,
	}
	return nil
}

func (m *MemoryDataStore) GetChatsOfPad(
	padId string,
	start int,
	end int,
) (*[]db.ChatMessageDBWithDisplayName, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var chatMessages []db.ChatMessageDBWithDisplayName

	for head := start; head <= end; head++ {
		chatMessageKey := calcChatMessageKey(padId, head)
		chatMessage, ok := m.chatPads[chatMessageKey]
		if ok {
			var displayName *string
			if chatMessage.AuthorId != nil {
				if authorFromDB, ok := m.authorStore[*chatMessage.AuthorId]; ok {
					displayName = authorFromDB.Name
				}
			}
			chatMessages = append(chatMessages, db.ChatMessageDBWithDisplayName{
				ChatMessageDB: chatMessage,
				DisplayName:   displayName,
			})
		}
	}

	return &chatMessages, nil
}

func (m *MemoryDataStore) GetAuthorIdsOfPadChats(id string) (*[]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	authorIdSet := make(map[string]struct{})

	for k, chatMessage := range m.chatPads {
		if strings.HasPrefix(k, id+":") {
			if chatMessage.AuthorId != nil {
				authorIdSet[*chatMessage.AuthorId] = struct{}{}
			}
		}
	}

	var authorIds []string
	for authorId := range authorIdSet {
		authorIds = append(authorIds, authorId)
	}

	return &authorIds, nil
}

func (m *MemoryDataStore) ClearChatAuthorship(authorId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for k, chatMessage := range m.chatPads {
		if chatMessage.AuthorId != nil && *chatMessage.AuthorId == authorId {
			chatMessage.AuthorId = nil
			m.chatPads[k] = chatMessage
		}
	}
	return nil
}

func (m *MemoryDataStore) RemoveChat(padId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for k := range m.chatPads {
		// Only "<padId>:<number>": a pad "a" must not take the chat of a
		// pad "a:b" with it.
		if rest, ok := strings.CutPrefix(k, padId+":"); ok && isDigits(rest) {
			delete(m.chatPads, k)
		}
	}
	delete(m.maxChat, padId)
	return nil
}

// ============== GROUP METHODS ==============

func (m *MemoryDataStore) SaveGroup(groupId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.groupStore[groupId] = groupId
	return nil
}

func (m *MemoryDataStore) RemoveGroup(groupId string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.groupStore, groupId)
	return nil
}

func (m *MemoryDataStore) GetGroup(groupId string) (*string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	group, ok := m.groupStore[groupId]
	if !ok {
		return nil, errors.New("group not found")
	}
	return &group, nil
}

func (m *MemoryDataStore) GetGroups() (*[]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	groups := make([]string, 0, len(m.groupStore))
	for id := range m.groupStore {
		groups = append(groups, id)
	}
	return &groups, nil
}

// ============== SESSION METHODS ==============

func (m *MemoryDataStore) GetSessionById(sessionID string) (*session2.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	retrievedSession, ok := m.sessionStore[sessionID]
	if !ok {
		return nil, nil
	}
	return &retrievedSession, nil
}

func (m *MemoryDataStore) SetSessionById(sessionID string, session session2.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sessionStore[sessionID] = session
	return nil
}

func (m *MemoryDataStore) RemoveSessionById(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.sessionStore[sessionID]
	if !ok {
		return errors.New(SessionNotFoundError)
	}
	delete(m.sessionStore, sessionID)
	return nil
}

// ============== QUERY/SEARCH METHODS ==============

func (m *MemoryDataStore) QueryPad(
	offset int,
	limit int,
	sortBy string,
	ascending bool,
	pattern string,
) (*db.PadDBSearchResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var padKeys []string
	for k := range m.padStore {
		padKeys = append(padKeys, k)
	}

	// Filter by pattern
	if pattern != "" {
		var filteredPadKeys []string
		for _, key := range padKeys {
			if strings.Contains(key, pattern) {
				filteredPadKeys = append(filteredPadKeys, key)
			}
		}
		padKeys = filteredPadKeys
	}

	// Sort
	if sortBy == "padName" {
		slices.Sort(padKeys)
	} else if sortBy == "lastEdited" {
		slices.SortFunc(padKeys, func(a, b string) int {
			padA := m.padStore[a]
			padB := m.padStore[b]
			if padA.UpdatedAt == nil && padB.UpdatedAt == nil {
				return 0
			}
			if padA.UpdatedAt == nil {
				return -1
			}
			if padB.UpdatedAt == nil {
				return 1
			}
			if padA.UpdatedAt.Before(*padB.UpdatedAt) {
				return -1
			}
			if padA.UpdatedAt.After(*padB.UpdatedAt) {
				return 1
			}
			return 0
		})
	}

	if !ascending {
		slices.Reverse(padKeys)
	}

	// Paginate
	padEnd := int(math.Min(float64(len(padKeys)), float64(offset+limit)))
	padStart := int(math.Max(0, float64(offset)))
	padsToSearch := padKeys[padStart:padEnd]

	padSearch := make([]db.PadDBSearch, 0, len(padsToSearch))
	for _, padKey := range padsToSearch {
		retrievedPad := m.padStore[padKey]
		var lastEdited int64
		if retrievedPad.UpdatedAt != nil {
			lastEdited = retrievedPad.UpdatedAt.UnixMilli()
		}
		padSearch = append(padSearch, db.PadDBSearch{
			Padname:        padKey,
			RevisionNumber: retrievedPad.Head,
			LastEdited:     lastEdited,
		})
	}

	return &db.PadDBSearchResult{
		TotalPads: len(padKeys),
		Pads:      padSearch,
	}, nil
}

func (m *MemoryDataStore) GetServerVersion() (*db.ServerVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.serverVersion, nil
}

func (m *MemoryDataStore) SaveServerVersion(version string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.serverVersion = &db.ServerVersion{
		Version:   version,
		UpdatedAt: time.Now(),
	}
	return nil
}

func (m *MemoryDataStore) GetOIDCStorageValue(key string) (*string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	value, ok := m.oidcStorage[key]
	if !ok {
		return nil, nil
	}
	return &value, nil
}

func (m *MemoryDataStore) SetOIDCStorageValue(key string, payload string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.oidcStorage[key] = payload
	return nil
}

func (m *MemoryDataStore) DeleteOIDCStorageValue(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.oidcStorage, key)
	return nil
}

// ============== SECRET ROTATION ==============

type memorySecretRow struct {
	prefix  string
	payload string
}

func (m *MemoryDataStore) SaveSecretParams(id string, prefix string, payload string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.secretParams[id] = memorySecretRow{prefix: prefix, payload: payload}
	return nil
}

func (m *MemoryDataStore) ListSecretParams(prefix string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	result := make(map[string]string)
	for id, row := range m.secretParams {
		if row.prefix == prefix {
			result[id] = row.payload
		}
	}
	return result, nil
}

func (m *MemoryDataStore) DeleteSecretParams(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.secretParams, id)
	return nil
}

// ============== OAUTH TOKEN TABLE METHODS ==============

// Access tokens

func (m *MemoryDataStore) CreateAccessToken(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, requestedAt, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.oauthAccessTokens[signature] = OAuthTokenRow{
		Signature:     signature,
		ClientID:      clientID,
		RequestID:     requestID,
		Scopes:        scopes,
		GrantedScopes: grantedScopes,
		FormData:      formData,
		SessionData:   sessionData,
		RequestedAt:   requestedAt,
		ExpiresAt:     expiresAt,
	}
	return nil
}

func (m *MemoryDataStore) GetAccessToken(signature string) (*OAuthTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.oauthAccessTokens[signature]
	if !ok {
		return nil, errors.New("access token not found")
	}
	return &row, nil
}

func (m *MemoryDataStore) DeleteAccessToken(signature string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.oauthAccessTokens, signature)
	return nil
}

func (m *MemoryDataStore) DeleteAccessTokensByRequestID(requestID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for sig, row := range m.oauthAccessTokens {
		if row.RequestID == requestID {
			delete(m.oauthAccessTokens, sig)
		}
	}
	return nil
}

// Refresh tokens

func (m *MemoryDataStore) CreateRefreshToken(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, active bool, accessTokenSignature string, requestedAt, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.oauthRefreshTokens[signature] = OAuthRefreshTokenRow{
		OAuthTokenRow: OAuthTokenRow{
			Signature:     signature,
			ClientID:      clientID,
			RequestID:     requestID,
			Scopes:        scopes,
			GrantedScopes: grantedScopes,
			FormData:      formData,
			SessionData:   sessionData,
			Active:        active,
			RequestedAt:   requestedAt,
			ExpiresAt:     expiresAt,
		},
		AccessTokenSignature: accessTokenSignature,
	}
	return nil
}

func (m *MemoryDataStore) GetRefreshToken(signature string) (*OAuthRefreshTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.oauthRefreshTokens[signature]
	if !ok {
		return nil, errors.New("refresh token not found")
	}
	return &row, nil
}

func (m *MemoryDataStore) DeleteRefreshToken(signature string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.oauthRefreshTokens, signature)
	return nil
}

func (m *MemoryDataStore) RevokeRefreshToken(signature string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.oauthRefreshTokens[signature]
	if !ok {
		return errors.New("refresh token not found")
	}
	row.Active = false
	m.oauthRefreshTokens[signature] = row
	return nil
}

func (m *MemoryDataStore) RevokeRefreshTokensByRequestID(requestID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for sig, row := range m.oauthRefreshTokens {
		if row.RequestID == requestID {
			row.Active = false
			m.oauthRefreshTokens[sig] = row
		}
	}
	return nil
}

// Auth codes

func (m *MemoryDataStore) CreateAuthCode(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, requestedAt, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.oauthAuthCodes[signature] = OAuthTokenRow{
		Signature:     signature,
		ClientID:      clientID,
		RequestID:     requestID,
		Scopes:        scopes,
		GrantedScopes: grantedScopes,
		FormData:      formData,
		SessionData:   sessionData,
		Active:        true,
		RequestedAt:   requestedAt,
		ExpiresAt:     expiresAt,
	}
	return nil
}

func (m *MemoryDataStore) GetAuthCode(signature string) (*OAuthTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.oauthAuthCodes[signature]
	if !ok {
		return nil, errors.New("auth code not found")
	}
	return &row, nil
}

func (m *MemoryDataStore) ConsumeAuthCode(signature string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.oauthAuthCodes[signature]
	if !ok || !row.Active {
		return false, nil
	}
	row.Active = false
	m.oauthAuthCodes[signature] = row
	return true, nil
}

func (m *MemoryDataStore) InvalidateAuthCode(signature string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.oauthAuthCodes[signature]
	if !ok {
		return errors.New("auth code not found")
	}
	row.Active = false
	m.oauthAuthCodes[signature] = row
	return nil
}

// PKCE

func (m *MemoryDataStore) CreatePKCE(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, requestedAt, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.oauthPKCE[signature] = OAuthTokenRow{
		Signature:     signature,
		ClientID:      clientID,
		RequestID:     requestID,
		Scopes:        scopes,
		GrantedScopes: grantedScopes,
		FormData:      formData,
		SessionData:   sessionData,
		RequestedAt:   requestedAt,
		ExpiresAt:     expiresAt,
	}
	return nil
}

func (m *MemoryDataStore) GetPKCE(signature string) (*OAuthTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.oauthPKCE[signature]
	if !ok {
		return nil, errors.New("PKCE not found")
	}
	return &row, nil
}

func (m *MemoryDataStore) DeletePKCE(signature string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.oauthPKCE, signature)
	return nil
}

// OIDC Sessions

func (m *MemoryDataStore) CreateOIDCSession(signature, clientID, requestID, scopes, grantedScopes, formData, sessionData string, requestedAt, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.oauthOIDCSessions[signature] = OAuthTokenRow{
		Signature:     signature,
		ClientID:      clientID,
		RequestID:     requestID,
		Scopes:        scopes,
		GrantedScopes: grantedScopes,
		FormData:      formData,
		SessionData:   sessionData,
		RequestedAt:   requestedAt,
		ExpiresAt:     expiresAt,
	}
	return nil
}

func (m *MemoryDataStore) GetOIDCSession(signature string) (*OAuthTokenRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.oauthOIDCSessions[signature]
	if !ok {
		return nil, errors.New("OIDC session not found")
	}
	return &row, nil
}

func (m *MemoryDataStore) DeleteOIDCSession(signature string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.oauthOIDCSessions, signature)
	return nil
}

// ============== LIFECYCLE ==============

func (m *MemoryDataStore) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return nil
}

func NewMemoryDataStore() *MemoryDataStore {
	return &MemoryDataStore{
		padLocks:           newProcessLocks(),
		leaders:            newLeaderSet(),
		clusterNodes:       map[string]ClusterNode{},
		apiKeys:            map[string]APIKey{},
		acc:                newMemAccounts(),
		tokens:             map[string]Token{},
		flags:              map[string]string{},
		padStore:           make(map[string]db.PadDB),
		padRevisions:       make(map[string]map[int]db.PadSingleRevision),
		authorStore:        make(map[string]db.AuthorDB),
		chatPads:           make(map[string]db.ChatMessageDB),
		maxRev:             make(map[string]int),
		maxChat:            make(map[string]int),
		sessionStore:       make(map[string]session2.Session),
		groupStore:         make(map[string]string),
		oidcStorage:        make(map[string]string),
		secretParams:       make(map[string]memorySecretRow),
		docSnapshots:       make(map[string]db.DocSnapshotDB),
		slidesAssets:       make(map[string]map[string]db.SlidesAssetDB),
		docOps:             make(map[string]map[int]db.DocOpDB),
		oauthAccessTokens:  make(map[string]OAuthTokenRow),
		oauthRefreshTokens: make(map[string]OAuthRefreshTokenRow),
		oauthAuthCodes:     make(map[string]OAuthTokenRow),
		oauthPKCE:          make(map[string]OAuthTokenRow),
		oauthOIDCSessions:  make(map[string]OAuthTokenRow),
	}
}

var _ DataStore = (*MemoryDataStore)(nil)

// copyStringPtr returns a pointer to a copy of *s. The store must not keep
// pointers it was given: callers pass pointers into live objects (a
// session's author), and what was stored would change when those do.
func copyStringPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
