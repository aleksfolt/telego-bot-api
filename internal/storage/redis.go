package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gotd/td/session"
	"github.com/redis/go-redis/v9"
)

// UpdateEntry is a single update read from the Redis Stream.
type UpdateEntry struct {
	// StreamID is the Redis Stream entry ID (e.g. "1234567890123-0").
	StreamID string
	// UpdateID is the Bot API update_id.
	UpdateID int
	// Payload is the raw JSON-encoded converter.Update.
	Payload []byte
}

const (
	// streamMaxLen is the approximate cap for updates per bot stream (MAXLEN ~). Delivered
	// updates leave the stream, so it only fills while the application does not accept
	// them (restart, deploy, outage), and then the oldest entries are cut off silently. The
	// busiest bot receives about 5000 updates a minute at peak, so 100k covers some twenty
	// minutes of downtime (10k covered two) at a few hundred MB of Redis memory at worst.
	streamMaxLen = 100_000
)

// updateStreamKey returns the Redis Stream key for a bot by its user ID.
func updateStreamKey(botID int64) string {
	return fmt.Sprintf("telego:updates:%d", botID)
}

// updateIDKey returns the Redis key for the monotonic update_id counter.
func updateIDKey(botID int64) string {
	return fmt.Sprintf("telego:update_id:%d", botID)
}

// WebhookData stores webhook configuration for a bot.
type WebhookData struct {
	URL              string    `json:"url"`
	SecretToken      string    `json:"secret_token,omitempty"`
	MaxConnections   int       `json:"max_connections,omitempty"`
	AllowedUpdates   []string  `json:"allowed_updates,omitempty"`
	LastErrorDate    int64     `json:"last_error_date,omitempty"`
	LastErrorMessage string    `json:"last_error_message,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// RedisStore provides persistent storage for bot sessions, webhooks, and peer caches.
type RedisStore struct {
	client *redis.Client

	seenSince atomic.Int64 // cached UpdatesSeenSince, Unix seconds
}

// NewRedisStore initializes connection to Redis.
func NewRedisStore(addr, password string, db int) *RedisStore {
	rdb := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})
	return &RedisStore{
		client: rdb,
	}
}

// Close terminates all active connections in the Redis connection pool.
func (r *RedisStore) Close() error {
	if r.client != nil {
		return r.client.Close()
	}
	return nil
}

// Ping checks Redis connectivity.
func (r *RedisStore) Ping(ctx context.Context) error {
	return r.client.Ping(ctx).Err()
}

// RegisterBot adds a bot token to the active registry set.
func (r *RedisStore) RegisterBot(ctx context.Context, token string) error {
	return r.client.SAdd(ctx, "telego:bots", token).Err()
}

// UnregisterBot removes a bot token from the active registry set.
func (r *RedisStore) UnregisterBot(ctx context.Context, token string) error {
	return r.client.SRem(ctx, "telego:bots", token).Err()
}

// GetRegisteredBots returns all registered bot tokens.
func (r *RedisStore) GetRegisteredBots(ctx context.Context) ([]string, error) {
	return r.client.SMembers(ctx, "telego:bots").Result()
}

// SaveWebhook saves webhook configuration for a bot.
func (r *RedisStore) SaveWebhook(ctx context.Context, token string, data *WebhookData) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	pipe := r.client.Pipeline()
	pipe.Set(ctx, fmt.Sprintf("telego:webhook:%s", token), raw, 0)
	pipe.SAdd(ctx, "telego:webhooks", token)
	_, err = pipe.Exec(ctx)
	return err
}

// GetWebhook returns webhook configuration for a bot.
func (r *RedisStore) GetWebhook(ctx context.Context, token string) (*WebhookData, error) {
	val, err := r.client.Get(ctx, fmt.Sprintf("telego:webhook:%s", token)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var data WebhookData
	if err := json.Unmarshal([]byte(val), &data); err != nil {
		return nil, err
	}
	return &data, nil
}

// DeleteWebhook removes webhook configuration.
func (r *RedisStore) DeleteWebhook(ctx context.Context, token string) error {
	pipe := r.client.Pipeline()
	pipe.Del(ctx, fmt.Sprintf("telego:webhook:%s", token))
	pipe.SRem(ctx, "telego:webhooks", token)
	_, err := pipe.Exec(ctx)
	return err
}

// GetWebhookTokens returns tokens of all bots with active webhooks.
func (r *RedisStore) GetWebhookTokens(ctx context.Context) ([]string, error) {
	tokens, err := r.client.SMembers(ctx, "telego:webhooks").Result()
	if err == nil && len(tokens) > 0 {
		return tokens, nil
	}

	// Fallback: scan telego:webhook:* keys for existing databases
	var result []string
	var cursor uint64
	for {
		keys, nextCursor, err := r.client.Scan(ctx, cursor, "telego:webhook:*", 100).Result()
		if err != nil {
			break
		}
		for _, k := range keys {
			t := strings.TrimPrefix(k, "telego:webhook:")
			if t != "" && t != "telego:webhooks" {
				result = append(result, t)
				_ = r.client.SAdd(ctx, "telego:webhooks", t)
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return result, nil
}

// UpdateWebhookDeliveryError records the last webhook delivery failure.
func (r *RedisStore) UpdateWebhookDeliveryError(ctx context.Context, token string, errMsg string) error {
	wh, err := r.GetWebhook(ctx, token)
	if err != nil || wh == nil {
		return err
	}
	wh.LastErrorDate = time.Now().Unix()
	wh.LastErrorMessage = errMsg
	return r.SaveWebhook(ctx, token, wh)
}

// PendingUpdatesCount returns the number of pending updates in the Redis Stream.
func (r *RedisStore) PendingUpdatesCount(ctx context.Context, botID int64) (int, error) {
	stream := updateStreamKey(botID)
	length, err := r.client.XLen(ctx, stream).Result()
	if err != nil {
		return 0, err
	}
	return int(length), nil
}

// SavePeer stores chat_id -> access_hash and peer_type in Redis.
func (r *RedisStore) SavePeer(ctx context.Context, token string, chatID, accessHash int64, peerType string) error {
	val := fmt.Sprintf("%d:%s", accessHash, peerType)
	return r.client.HSet(ctx, fmt.Sprintf("telego:peers:%s", token), strconv.FormatInt(chatID, 10), val).Err()
}

// SavePeers stores several peers at once; values use the SavePeer "<access_hash>:<type>" format.
func (r *RedisStore) SavePeers(ctx context.Context, token string, peers map[string]string) error {
	if len(peers) == 0 {
		return nil
	}
	return r.client.HSet(ctx, fmt.Sprintf("telego:peers:%s", token), peers).Err()
}

// DeletePeer removes a stored peer, e.g. after Telegram rejected its access_hash.
func (r *RedisStore) DeletePeer(ctx context.Context, token string, chatID int64) error {
	return r.client.HDel(ctx, fmt.Sprintf("telego:peers:%s", token), strconv.FormatInt(chatID, 10)).Err()
}

// GetPeer retrieves access_hash and peer_type for a chat_id.
func (r *RedisStore) GetPeer(ctx context.Context, token string, chatID int64) (int64, string, bool, error) {
	val, err := r.client.HGet(ctx, fmt.Sprintf("telego:peers:%s", token), strconv.FormatInt(chatID, 10)).Result()
	if errors.Is(err, redis.Nil) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}

	parts := strings.SplitN(val, ":", 2)
	if len(parts) != 2 {
		return 0, "", false, nil
	}

	hash, _ := strconv.ParseInt(parts[0], 10, 64)
	return hash, parts[1], true, nil
}

// ------------------------------------------------------------------------------------------------
// Media Reference Cache (InputPhoto / InputDocument)
// ------------------------------------------------------------------------------------------------

// cachedInputPhoto is the serialisable form of tg.InputPhoto.
type cachedInputPhoto struct {
	ID            int64  `json:"id"`
	AccessHash    int64  `json:"ah"`
	FileReference []byte `json:"fr"`
}

// cachedInputDoc is the serialisable form of tg.InputDocument.
type cachedInputDoc struct {
	ID            int64  `json:"id"`
	AccessHash    int64  `json:"ah"`
	FileReference []byte `json:"fr"`
}

const mediaCacheTTL = 7 * 24 * time.Hour

// mediaCacheKey returns the Redis Hash key that stores all photo cache entries for a bot.
func mediaCacheKey(botID int64) string {
	return fmt.Sprintf("telego:mediacache:photo:%d", botID)
}

// docCacheKey returns the Redis Hash key that stores all document cache entries for a bot.
func docCacheKey(botID int64) string {
	return fmt.Sprintf("telego:mediacache:doc:%d", botID)
}

// SavePhotoCache persists a URL→InputPhoto mapping to Redis for the given bot.
// urlKey is the raw URL string (used as hash field).
func (r *RedisStore) SavePhotoCache(ctx context.Context, botID int64, urlKey string, id, accessHash int64, fileRef []byte) error {
	val, err := json.Marshal(cachedInputPhoto{ID: id, AccessHash: accessHash, FileReference: fileRef})
	if err != nil {
		return err
	}
	pipe := r.client.Pipeline()
	pipe.HSet(ctx, mediaCacheKey(botID), urlKey, val)
	pipe.Expire(ctx, mediaCacheKey(botID), mediaCacheTTL)
	_, err = pipe.Exec(ctx)
	return err
}

// GetPhotoCache retrieves an InputPhoto from Redis for the given bot and URL key.
// Returns (id, accessHash, fileRef, true) on hit, (0, 0, nil, false) on miss.
func (r *RedisStore) GetPhotoCache(ctx context.Context, botID int64, urlKey string) (int64, int64, []byte, bool) {
	val, err := r.client.HGet(ctx, mediaCacheKey(botID), urlKey).Bytes()
	if err != nil {
		return 0, 0, nil, false
	}
	var c cachedInputPhoto
	if err := json.Unmarshal(val, &c); err != nil {
		return 0, 0, nil, false
	}
	return c.ID, c.AccessHash, c.FileReference, true
}

// SaveDocCache persists a URL→InputDocument mapping to Redis for the given bot.
func (r *RedisStore) SaveDocCache(ctx context.Context, botID int64, urlKey string, id, accessHash int64, fileRef []byte) error {
	val, err := json.Marshal(cachedInputDoc{ID: id, AccessHash: accessHash, FileReference: fileRef})
	if err != nil {
		return err
	}
	pipe := r.client.Pipeline()
	pipe.HSet(ctx, docCacheKey(botID), urlKey, val)
	pipe.Expire(ctx, docCacheKey(botID), mediaCacheTTL)
	_, err = pipe.Exec(ctx)
	return err
}

// GetDocCache retrieves an InputDocument from Redis for the given bot and URL key.
func (r *RedisStore) GetDocCache(ctx context.Context, botID int64, urlKey string) (int64, int64, []byte, bool) {
	val, err := r.client.HGet(ctx, docCacheKey(botID), urlKey).Bytes()
	if err != nil {
		return 0, 0, nil, false
	}
	var c cachedInputDoc
	if err := json.Unmarshal(val, &c); err != nil {
		return 0, 0, nil, false
	}
	return c.ID, c.AccessHash, c.FileReference, true
}

// ------------------------------------------------------------------------------------------------
// Update Queue (Redis Streams)
// ------------------------------------------------------------------------------------------------

// NextUpdateID atomically increments the persistent update_id counter for a bot
// and returns the new value. This survives process restarts.
func (r *RedisStore) NextUpdateID(ctx context.Context, botID int64) (int, error) {
	n, err := r.client.Incr(ctx, updateIDKey(botID)).Result()
	if err != nil {
		return 0, fmt.Errorf("incr update_id: %w", err)
	}
	return int(n), nil
}

func seenKey(botID int64, identity string) string {
	return fmt.Sprintf("telego:seen:%d:%s", botID, identity)
}

// MarkUpdateSeen remembers the identity of an update for ttl and reports whether it was
// seen for the first time. Updates replayed by updates.getDifference are delivered only
// when this returns true.
func (r *RedisStore) MarkUpdateSeen(ctx context.Context, botID int64, identity string, ttl time.Duration) (bool, error) {
	return r.client.SetNX(ctx, seenKey(botID, identity), 1, ttl).Result()
}

// IsUpdateSeen reports whether the identity of an update was already persisted.
func (r *RedisStore) IsUpdateSeen(ctx context.Context, botID int64, identity string) (bool, error) {
	n, err := r.client.Exists(ctx, seenKey(botID, identity)).Result()
	return n > 0, err
}

// UpdatesSeenSince returns the moment this Redis started to remember delivered updates
// (see MarkUpdateSeen); the first call records it. What was delivered before it is
// unknown, so a replayed update from before it cannot be told from a missed one.
func (r *RedisStore) UpdatesSeenSince(ctx context.Context) (time.Time, error) {
	if since := r.seenSince.Load(); since != 0 {
		return time.Unix(since, 0), nil
	}
	const key = "telego:seen_since"
	if err := r.client.SetNX(ctx, key, time.Now().Unix(), 0).Err(); err != nil {
		return time.Time{}, fmt.Errorf("set updates seen since: %w", err)
	}
	since, err := r.client.Get(ctx, key).Int64()
	if err != nil {
		return time.Time{}, fmt.Errorf("get updates seen since: %w", err)
	}
	r.seenSince.Store(since)
	return time.Unix(since, 0), nil
}

// AppendUpdate writes a serialized update payload to the bot's Redis Stream.
// updateID must be obtained via NextUpdateID to guarantee monotonicity across restarts.
// The stream is capped at streamMaxLen entries (~).
func (r *RedisStore) AppendUpdate(ctx context.Context, botID int64, updateID int, payload []byte) error {
	args := &redis.XAddArgs{
		Stream: updateStreamKey(botID),
		MaxLen: streamMaxLen,
		Approx: true,
		Values: map[string]any{
			"uid":  strconv.Itoa(updateID),
			"data": string(payload),
		},
	}
	return r.client.XAdd(ctx, args).Err()
}

// ReadUpdates reads up to limit updates from the bot's stream, starting from the entry
// whose update_id >= offset (Bot API semantics). If blockDuration > 0 and the stream is
// empty or all entries are below offset, the call blocks up to blockDuration.
// Returns an empty slice (not nil) when no updates are available.
func (r *RedisStore) ReadUpdates(ctx context.Context, botID int64, offset, limit int, blockDuration time.Duration) ([]UpdateEntry, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}

	// Scan pages to locate the requested update_id, without assuming it is
	// within the first limit+100 entries of the stream.
	cursor := "0-0"
	result := make([]UpdateEntry, 0)
	for {
		entries, err := r.ReadUpdatesAfter(ctx, botID, cursor, 100, 0)
		if err != nil {
			return nil, err
		}
		if len(entries) == 0 {
			break
		}
		for _, entry := range entries {
			cursor = entry.StreamID
			if offset <= 0 || entry.UpdateID >= offset {
				result = append(result, entry)
				if len(result) == limit {
					return result, nil
				}
			}
		}
	}
	if len(result) > 0 || blockDuration <= 0 {
		return result, nil
	}
	entries, err := r.ReadUpdatesAfter(ctx, botID, cursor, limit, blockDuration)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if offset <= 0 || entry.UpdateID >= offset {
			result = append(result, entry)
		}
	}
	return result, nil
}

// ReadUpdatesAfter reads after an exact Redis stream cursor. Keeping the cursor
// for XREAD closes the gap between checking the queue and starting a blocking read.
func (r *RedisStore) ReadUpdatesAfter(ctx context.Context, botID int64, cursor string, limit int, block time.Duration) ([]UpdateEntry, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	if cursor == "" {
		cursor = "0-0"
	}
	key := updateStreamKey(botID)
	entries, err := r.client.XRangeN(ctx, key, "("+cursor, "+", int64(limit)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("xrange: %w", err)
	}
	if len(entries) > 0 || block <= 0 {
		return filterEntries(entries, 0, limit), nil
	}
	streams, err := r.client.XRead(ctx, &redis.XReadArgs{
		Streams: []string{key, cursor}, Count: int64(limit), Block: block,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return []UpdateEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("xread: %w", err)
	}
	if len(streams) == 0 {
		return []UpdateEntry{}, nil
	}
	return filterEntries(streams[0].Messages, 0, limit), nil
}

// filterEntries converts raw Redis Stream messages to UpdateEntry, keeping only
// those whose update_id >= offset and capping at limit results.
func filterEntries(messages []redis.XMessage, offset, limit int) []UpdateEntry {
	var out []UpdateEntry
	for _, msg := range messages {
		uidStr, _ := msg.Values["uid"].(string)
		data, _ := msg.Values["data"].(string)
		uid, _ := strconv.Atoi(uidStr)
		if offset > 0 && uid < offset {
			continue
		}
		out = append(out, UpdateEntry{
			StreamID: msg.ID,
			UpdateID: uid,
			Payload:  []byte(data),
		})
		if len(out) >= limit {
			break
		}
	}
	if out == nil {
		return []UpdateEntry{}
	}
	return out
}

// AckUpdates trims the stream by removing all entries whose update_id < offset,
// implementing the Bot API offset acknowledgement contract.
// It reads the stream, collects IDs of entries with uid < offset, and deletes them.
func (r *RedisStore) AckUpdates(ctx context.Context, botID int64, offset int) error {
	if offset <= 0 {
		return nil
	}
	streamKey := updateStreamKey(botID)
	// update_ids grow in stream order (one writer per bot), so only the head of the
	// stream can be acknowledged: page from the start and stop at the first entry that
	// is not, instead of reading the whole stream (up to streamMaxLen) on every poll.
	cursor := "-"
	for {
		msgs, err := r.client.XRangeN(ctx, streamKey, cursor, "+", 100).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				return nil
			}
			return fmt.Errorf("xrange for ack: %w", err)
		}
		var toDelete []string
		done := len(msgs) < 100
		for _, msg := range msgs {
			uidStr, _ := msg.Values["uid"].(string)
			uid, _ := strconv.Atoi(uidStr)
			if uid >= offset {
				done = true
				break
			}
			toDelete = append(toDelete, msg.ID)
		}
		if len(toDelete) != 0 {
			if err := r.client.XDel(ctx, streamKey, toDelete...).Err(); err != nil {
				return fmt.Errorf("xdel for ack: %w", err)
			}
			cursor = "(" + toDelete[len(toDelete)-1]
		}
		if done || len(toDelete) == 0 {
			return nil
		}
	}
}

// AckUpdate removes exactly one delivered stream entry. Webhook delivery may
// complete out of order, so the polling offset acknowledgement is not suitable.
func (r *RedisStore) AckUpdate(ctx context.Context, botID int64, streamID string) error {
	return r.client.XDel(ctx, updateStreamKey(botID), streamID).Err()
}

// DropPendingUpdates discards the queue while preserving monotonically increasing IDs.
func (r *RedisStore) DropPendingUpdates(ctx context.Context, botID int64) error {
	return r.client.Del(ctx, updateStreamKey(botID)).Err()
}

// ------------------------------------------------------------------------------------------------
// Unmarshalling helper
// ------------------------------------------------------------------------------------------------

// UnmarshalUpdatePayload is a convenience helper to decode an UpdateEntry payload.
func UnmarshalUpdatePayload[T any](entry UpdateEntry) (*T, error) {
	var v T
	if err := json.Unmarshal(entry.Payload, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// BotSessionStorage implements gotd session.Storage backed by Redis.

type BotSessionStorage struct {
	client *redis.Client
	key    string
}

// SessionStorage returns a session.Storage implementation for a specific bot token.
func (r *RedisStore) SessionStorage(token string) session.Storage {
	return &BotSessionStorage{
		client: r.client,
		key:    fmt.Sprintf("telego:session:%s", token),
	}
}

// LoadSession loads MTProto session bytes from Redis.
func (s *BotSessionStorage) LoadSession(ctx context.Context) ([]byte, error) {
	val, err := s.client.Get(ctx, s.key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, session.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return val, nil
}

// StoreSession saves MTProto session bytes to Redis.
func (s *BotSessionStorage) StoreSession(ctx context.Context, data []byte) error {
	return s.client.Set(ctx, s.key, data, 0).Err()
}

// DeleteSession removes MTProto session bytes from Redis for a given token.
func (r *RedisStore) DeleteSession(ctx context.Context, token string) error {
	return r.client.Del(ctx, fmt.Sprintf("telego:session:%s", token)).Err()
}

// SaveBotProfile caches the bot User profile JSON in Redis for instant getMe responses.
func (r *RedisStore) SaveBotProfile(ctx context.Context, token string, profile []byte) error {
	return r.client.Set(ctx, fmt.Sprintf("telego:profile:%s", token), profile, 0).Err()
}

// GetBotProfile retrieves cached bot User profile JSON from Redis.
func (r *RedisStore) GetBotProfile(ctx context.Context, token string) ([]byte, error) {
	val, err := r.client.Get(ctx, fmt.Sprintf("telego:profile:%s", token)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	return val, err
}

// DeleteBotProfile removes cached bot User profile JSON from Redis.
func (r *RedisStore) DeleteBotProfile(ctx context.Context, token string) error {
	return r.client.Del(ctx, fmt.Sprintf("telego:profile:%s", token)).Err()
}

// SaveBusinessConnection caches a serialized BusinessConnection in Redis.
func (r *RedisStore) SaveBusinessConnection(ctx context.Context, connectionID string, data []byte) error {
	return r.client.Set(ctx, fmt.Sprintf("telego:busconn:%s", connectionID), data, 30*24*time.Hour).Err()
}

// GetBusinessConnection retrieves a serialized BusinessConnection from Redis.
func (r *RedisStore) GetBusinessConnection(ctx context.Context, connectionID string) ([]byte, error) {
	val, err := r.client.Get(ctx, fmt.Sprintf("telego:busconn:%s", connectionID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	return val, err
}
