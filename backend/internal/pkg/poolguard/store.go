package poolguard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Store shares bounded, deduplicated outcomes between nodes on the same ledger.
// Redis TIME owns the window clock. It stores no bodies, URLs, customer IDs or keys.
type Store struct {
	Redis redis.UniversalClient
	scope string
}

func NewStore(r redis.UniversalClient, database string) *Store {
	h := sha256.Sum256([]byte(database))
	return &Store{Redis: r, scope: hex.EncodeToString(h[:8])}
}
func (s *Store) key(account int64, version string) string {
	return fmt.Sprintf("pool-error-guard:v1:{%s:%d:%s}", s.scope, account, version)
}

const recordLua = `
local now=redis.call('TIME')
local ms=tonumber(now[1])*1000+math.floor(tonumber(now[2])/1000)
if ARGV[3]=='1' then redis.call('SET',KEYS[3],ms,'PX',3660000) end
if ARGV[1]~='' then
 local added=redis.call('ZADD',KEYS[1],'NX',ms,ARGV[1])
 if added==1 and ARGV[2]=='1' then redis.call('ZADD',KEYS[2],ms,ARGV[1]) end
 for i=1,2 do redis.call('ZREMRANGEBYSCORE',KEYS[i],'-inf','('..(ms-tonumber(ARGV[4]))) end
 local count=redis.call('ZCARD',KEYS[1])
 if count>10000 then
  local dropped=redis.call('ZRANGE',KEYS[1],0,count-10001)
  for _,id in ipairs(dropped) do redis.call('ZREM',KEYS[2],id) end
  redis.call('ZREMRANGEBYRANK',KEYS[1],0,count-10001)
  redis.call('SET',KEYS[3],ms,'PX',3660000)
 end
 redis.call('PEXPIRE',KEYS[1],3660000)
 redis.call('PEXPIRE',KEYS[2],3660000)
end
return 1`

func (s *Store) Record(ctx context.Context, account int64, version, id string, failed, gap bool, windowMinutes ...int) error {
	if s == nil || s.Redis == nil {
		return fmt.Errorf("pool error evidence unavailable")
	}
	k := s.key(account, version)
	f, g := "0", "0"
	if failed {
		f = "1"
	}
	if gap {
		g = "1"
	}
	minutes := 60
	if len(windowMinutes) > 0 {
		minutes = windowMinutes[0]
	}
	if minutes < 1 || minutes > 60 {
		return fmt.Errorf("invalid pool error window")
	}
	return s.Redis.Eval(ctx, recordLua, []string{k, k + ":failed", k + ":gap"}, id, f, g, minutes*60000).Err()
}

const snapshotLua = `
local now=redis.call('TIME')
local ms=tonumber(now[1])*1000+math.floor(tonumber(now[2])/1000)
local lo=ms-tonumber(ARGV[1])
local gap=tonumber(redis.call('GET',KEYS[3]) or '0')
local total=redis.call('ZCOUNT',KEYS[1],lo,ms)
local failed=redis.call('ZCOUNT',KEYS[2],lo,ms)
return {total,failed,gap>=lo and 0 or 1,lo,ms}`

func (s *Store) Snapshot(ctx context.Context, account int64, version string, minutes int) (Evidence, error) {
	var e Evidence
	if s == nil || s.Redis == nil {
		return e, fmt.Errorf("pool error evidence unavailable")
	}
	k := s.key(account, version)
	v, err := s.Redis.Eval(ctx, snapshotLua, []string{k, k + ":failed", k + ":gap"}, int64(time.Duration(minutes)*time.Minute/time.Millisecond)).Slice()
	if err != nil {
		return e, err
	}
	if len(v) != 5 {
		return e, fmt.Errorf("invalid pool error evidence")
	}
	n := make([]int64, 5)
	for i, x := range v {
		n[i], err = strconv.ParseInt(fmt.Sprint(x), 10, 64)
		if err != nil {
			return e, err
		}
	}
	return Evidence{Total: n[0], Failures: n[1], Ready: n[2] == 1, StartMS: n[3], EndMS: n[4]}, nil
}
