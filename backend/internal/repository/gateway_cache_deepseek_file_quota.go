package repository

import (
	"context"
	"errors"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

var _ service.DeepseekFileUploadStore = (*gatewayCache)(nil)

func deepseekUploadHolds(userID int64) string {
	return "deepseek_upload_holds:" + strconv.FormatInt(userID, 10)
}

// Count existing records at admission; no lazy migration/counter can omit old
// files. All gateways serialize admission and commit in Redis. The hard scan
// bound fails closed on unexpectedly large legacy inventories.
var reserveDeepseekFileUpload = redis.NewScript(`
local now = tonumber(redis.call('TIME')[1])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now)
local ids = redis.call('ZRANGEBYSCORE', KEYS[1], now, '+inf', 'LIMIT', 0, tonumber(ARGV[5]) + 1)
if #ids > tonumber(ARGV[5]) or redis.call('HLEN', KEYS[2]) > tonumber(ARGV[5]) then return -1 end
local count, bytes = 0, 0
for _, id in ipairs(ids) do
  local raw = redis.call('GET', KEYS[1]..':'..id)
  if not raw then return -2 end
  local ok, file = pcall(cjson.decode, raw)
  if not ok or type(file) ~= 'table' or type(file.Bytes) ~= 'number' or file.Bytes < 0 then return -2 end
  if not file.ExpiresAt or file.ExpiresAt == 0 or file.ExpiresAt > now then
    count = count + 1
    bytes = bytes + file.Bytes
  end
end
for _, raw in ipairs(redis.call('HVALS', KEYS[2])) do
  local size = tonumber(raw)
  if not size or size < 0 then return -2 end
  count = count + 1
  bytes = bytes + size
end
if count + 1 > tonumber(ARGV[2]) or bytes + tonumber(ARGV[1]) > tonumber(ARGV[3]) then return -1 end
if redis.call('HSETNX', KEYS[2], ARGV[4], ARGV[1]) ~= 1 then return -2 end
return 1
`)

func (c *gatewayCache) ReserveDeepseekFileUpload(ctx context.Context, userID, size int64, maxFiles int, maxBytes int64) (string, error) {
	if userID <= 0 || size < 0 || maxFiles < 1 || maxFiles > config.DeepseekFileInventoryScanLimit || maxBytes < 1 || maxBytes > 1<<50 {
		return "", errors.New("invalid DeepSeek upload quota")
	}
	token := uuid.NewString()
	result, err := reserveDeepseekFileUpload.Run(ctx, c.rdb, []string{fileKeyPrefix(ctx) + deepseekUserFileIndex(userID), fileKeyPrefix(ctx) + deepseekUploadHolds(userID)},
		size, maxFiles, maxBytes, token, config.DeepseekFileInventoryScanLimit).Int()
	if err != nil {
		return "", err
	}
	if result == -1 {
		return "", service.ErrDeepseekFileQuota
	}
	if result != 1 {
		return "", errors.New("DeepSeek file quota inventory is incomplete")
	}
	return token, nil
}

func (c *gatewayCache) ReleaseDeepseekFileUpload(ctx context.Context, userID int64, token string) error {
	if userID <= 0 || token == "" {
		return errors.New("invalid DeepSeek upload reservation")
	}
	return c.rdb.HDel(ctx, fileKeyPrefix(ctx)+deepseekUploadHolds(userID), token).Err()
}

func (c *gatewayCache) CommitDeepseekFileUpload(ctx context.Context, userID int64, file service.DeepseekFile, token string) error {
	if token == "" {
		return errors.New("missing DeepSeek upload reservation")
	}
	return c.saveDeepseekFile(ctx, userID, file, token)
}
