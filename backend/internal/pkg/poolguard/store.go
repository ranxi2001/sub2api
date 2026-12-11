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

func (s *Store) gapKey() string {
	return fmt.Sprintf("pool-error-guard:v1:{%s}:gaps", s.scope)
}

type Gap struct {
	Account int64
	Version string // Empty only when the account/policy could not be loaded.
}

func (g Gap) member() string {
	return fmt.Sprintf("%d:%s", g.Account, g.Version)
}

// Known gaps retain policy/recovery scope; a failed load fences the account
// without a version. Overflow fences the ledger conservatively. Every fence
// ages out with the evaluated policy's window.
const gapsLua = `
local now=redis.call('TIME')
local ms=tonumber(now[1])*1000+math.floor(tonumber(now[2])/1000)
redis.call('ZREMRANGEBYSCORE',KEYS[1],'-inf','('..(ms-3600000))
for i=2,#ARGV do redis.call('ZADD',KEYS[1],ms,ARGV[i]) end
if ARGV[1]=='1' or redis.call('ZCARD',KEYS[1])>4096 then
 redis.call('SET',KEYS[2],ms,'PX',3660000)
 redis.call('ZREMRANGEBYRANK',KEYS[1],0,-4097)
end
redis.call('PEXPIRE',KEYS[1],3660000)
return 1`

func (s *Store) MarkGaps(ctx context.Context, gaps []Gap, overflow bool) error {
	if s == nil || s.Redis == nil {
		return fmt.Errorf("pool error evidence unavailable")
	}
	flag := "0"
	if overflow {
		flag = "1"
	}
	args := []any{flag}
	for _, gap := range gaps {
		args = append(args, gap.member())
	}
	k := s.gapKey()
	return s.Redis.Eval(ctx, gapsLua, []string{k, k + ":overflow"}, args...).Err()
}

// Admission is independent of collector slots, account loads, and the batched
// gap publisher. Its lease covers an hour, then remains an incomplete event for
// the selected policy window. No caller/body data enters the ledger.
const admitLua = `
local now=redis.call('TIME')
local ms=tonumber(now[1])*1000+math.floor(tonumber(now[2])/1000)
local deadline=ms+3600000
redis.call('ZREMRANGEBYSCORE',KEYS[1],'-inf','('..(ms-3600000))
redis.call('ZADD',KEYS[1],deadline,ARGV[1])
if redis.call('ZCARD',KEYS[1])>10000 then
 local gap=tonumber(redis.call('GET',KEYS[2]) or '0')
 redis.call('SET',KEYS[2],math.max(gap,deadline),'PX',7260000)
 redis.call('ZREMRANGEBYRANK',KEYS[1],0,-10001)
end
redis.call('PEXPIRE',KEYS[1],7260000)
redis.call('INCR',KEYS[3])
redis.call('PEXPIRE',KEYS[3],7260000)
return 1`

func (s *Store) Admit(ctx context.Context, account int64, id string) error {
	if s == nil || s.Redis == nil {
		return fmt.Errorf("pool error evidence unavailable")
	}
	k := s.key(account, "admission")
	return s.Redis.Eval(ctx, admitLua, []string{k + ":pending", k + ":gap", k + ":revision"}, id).Err()
}

const settleAdmissionLua = `
if ARGV[2]=='1' then
 local now=redis.call('TIME')
 local ms=tonumber(now[1])*1000+math.floor(tonumber(now[2])/1000)
 local gap=tonumber(redis.call('GET',KEYS[2]) or '0')
 redis.call('SET',KEYS[2],math.max(gap,ms),'PX',7260000)
end
redis.call('ZREM',KEYS[1],ARGV[1])
redis.call('INCR',KEYS[3])
redis.call('PEXPIRE',KEYS[3],7260000)
return 1`

// SettleAdmission removes only this attempt. A lost observation becomes a gap
// in the same atomic operation, so a busy/failed publisher cannot expose it.
func (s *Store) SettleAdmission(ctx context.Context, account int64, id string, lost bool) error {
	if s == nil || s.Redis == nil {
		return fmt.Errorf("pool error evidence unavailable")
	}
	flag := "0"
	if lost {
		flag = "1"
	}
	k := s.key(account, "admission")
	return s.Redis.Eval(ctx, settleAdmissionLua, []string{k + ":pending", k + ":gap", k + ":revision"}, id, flag).Err()
}

// Arm a bounded shared fence before writing an outcome. If the outcome write
// fails (including on just one gateway), other evaluators still see uncertainty.
// Record removes only its own fence atomically with the successful write.
const prepareLua = `
local now=redis.call('TIME')
local ms=tonumber(now[1])*1000+math.floor(tonumber(now[2])/1000)
redis.call('ZREMRANGEBYSCORE',KEYS[1],'-inf','('..(ms-3600000))
redis.call('ZADD',KEYS[1],ms,ARGV[1])
if redis.call('ZCARD',KEYS[1])>10000 then
 redis.call('SET',KEYS[2],ms,'PX',3660000)
 redis.call('ZREMRANGEBYRANK',KEYS[1],0,-10001)
end
redis.call('PEXPIRE',KEYS[1],3660000)
return 1`

func (s *Store) PrepareRecord(ctx context.Context, account int64, version, id string) error {
	if s == nil || s.Redis == nil {
		return fmt.Errorf("pool error evidence unavailable")
	}
	k := s.key(account, version)
	return s.Redis.Eval(ctx, prepareLua, []string{k + ":pending", k + ":gap"}, id).Err()
}

// Fence every account while a publisher drains its bounded local queue. New
// gaps can arrive for any account while an earlier batch is in flight.
func (s *Store) BeginGapPublication(ctx context.Context, id string) error {
	if s == nil || s.Redis == nil {
		return fmt.Errorf("pool error evidence unavailable")
	}
	k := s.gapKey()
	return s.Redis.Eval(ctx, prepareLua, []string{k + ":publishing", k + ":overflow"}, id).Err()
}

func (s *Store) EndGapPublication(ctx context.Context, id string) error {
	return s.Redis.ZRem(ctx, s.gapKey()+":publishing", id).Err()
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
 redis.call('ZREM',KEYS[4],ARGV[1])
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
	return s.Redis.Eval(ctx, recordLua, []string{k, k + ":failed", k + ":gap", k + ":pending"}, id, f, g, minutes*60000).Err()
}

const snapshotLua = `
local now=redis.call('TIME')
local ms=tonumber(now[1])*1000+math.floor(tonumber(now[2])/1000)
local lo=ms-tonumber(ARGV[1])
local gap=tonumber(redis.call('GET',KEYS[3]) or '0')
local pending=redis.call('ZCOUNT',KEYS[4],lo,ms)
local total=redis.call('ZCOUNT',KEYS[1],lo,ms)
local failed=redis.call('ZCOUNT',KEYS[2],lo,ms)
return {total,failed,(gap>=lo or pending>0) and 0 or 1,lo,ms}`

const gapSnapshotLua = `
local lo=tonumber(ARGV[3])
local gap=tonumber(redis.call('ZSCORE',KEYS[1],ARGV[1]) or '0')
local unknown=tonumber(redis.call('ZSCORE',KEYS[1],ARGV[2]) or '0')
local overflow=tonumber(redis.call('GET',KEYS[2]) or '0')
local publishing=redis.call('ZCOUNT',KEYS[3],lo,'+inf')
return (gap>=lo or unknown>=lo or overflow>=lo or publishing>0) and 0 or 1`

const admissionSnapshotLua = `
local lo=tonumber(ARGV[1])
local pending=redis.call('ZCOUNT',KEYS[1],lo,'+inf')
local gap=tonumber(redis.call('GET',KEYS[2]) or '0')
return {(pending>0 or gap>=lo) and 0 or 1,redis.call('GET',KEYS[3]) or '0'}`

func (s *Store) Snapshot(ctx context.Context, account int64, version string, minutes int) (Evidence, error) {
	var e Evidence
	if s == nil || s.Redis == nil {
		return e, fmt.Errorf("pool error evidence unavailable")
	}
	k := s.key(account, version)
	admission := s.key(account, "admission")
	// Bracket the counts with the account admission revision. A completion
	// between counting and checking pending intents must not expose old counts
	// after removing its intent (including a success missing from those counts).
	revision, err := s.Redis.Get(ctx, admission+":revision").Result()
	if err != nil && err != redis.Nil {
		return e, err
	}
	if err == redis.Nil {
		revision = "0"
	}
	window := int64(time.Duration(minutes) * time.Minute / time.Millisecond)
	v, err := s.Redis.Eval(ctx, snapshotLua, []string{k, k + ":failed", k + ":gap", k + ":pending"}, window).Slice()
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
	g := s.gapKey()
	// Use the count snapshot's lower bound. A later TIME could expire a gap
	// while retaining the older denominator that the gap invalidates.
	ready, err := s.Redis.Eval(ctx, gapSnapshotLua, []string{g, g + ":overflow", g + ":publishing"}, (Gap{Account: account, Version: version}).member(), (Gap{Account: account}).member(), n[3]).Int64()
	if err != nil {
		return e, err
	}
	admitted, err := s.Redis.Eval(ctx, admissionSnapshotLua, []string{admission + ":pending", admission + ":gap", admission + ":revision"}, n[3]).Slice()
	if err != nil {
		return e, err
	}
	if len(admitted) != 2 {
		return e, fmt.Errorf("invalid pool admission evidence")
	}
	return Evidence{Total: n[0], Failures: n[1], Ready: n[2] == 1 && ready == 1 && fmt.Sprint(admitted[0]) == "1" && fmt.Sprint(admitted[1]) == revision, StartMS: n[3], EndMS: n[4]}, nil
}
