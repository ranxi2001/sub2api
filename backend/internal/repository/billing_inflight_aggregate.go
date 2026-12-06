package repository

import "github.com/redis/go-redis/v9"

// SetInflightAggregationEpoch is called once during service construction, before
// request handling. Every writer sharing these keys must use the same epoch.
// Legacy binaries do not maintain totals: drain them before enabling this path,
// and choose a fresh epoch whenever re-enabling after a legacy rollback.
func (c *billingCache) SetInflightAggregationEpoch(epoch string) {
	c.inflightAggregationEpoch = epoch
}

func (c *billingCache) inflightScript(legacy, aggregate *redis.Script, zkey, hkey string) (*redis.Script, []string) {
	keys := []string{zkey, hkey}
	if c.inflightAggregationEpoch == "" {
		return legacy, keys
	}
	// The existing hash tag keeps all three keys in the same Redis Cluster slot.
	return aggregate, append(keys, hkey+":total:"+c.inflightAggregationEpoch)
}

// Only initialization visits all indexed reservations. Admission, renewal and
// release otherwise update the total by delta. Expiry work is proportional to
// expired members, with bounded Redis replies and no Lua unpack argument limit.
// The amount hash contains only request IDs, so legacy readers can still read it
// after a coordinated rollback (but must not run concurrently with this mode).
const inflightAggregatePrelude = `
local function load_total()
    local cached = redis.call('GET', KEYS[3])
    if cached then return tonumber(cached) end
    local sum = 0
    local offset = 0
    repeat
        local ids = redis.call('ZRANGE', KEYS[1], offset, offset + 127)
        for _, id in ipairs(ids) do
            sum = sum + (tonumber(redis.call('HGET', KEYS[2], id)) or 0)
        end
        if #ids < 128 then break end
        offset = offset + #ids
    until false
    return sum
end
local function remove_member(sum, id)
    local amount = tonumber(redis.call('HGET', KEYS[2], id)) or 0
    local removed = redis.call('ZREM', KEYS[1], id)
    redis.call('HDEL', KEYS[2], id)
    if removed == 1 then sum = sum - amount end
    return sum
end
local function expire_members(sum, now)
    repeat
        local ids = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', now, 'LIMIT', 0, 128)
        for _, id in ipairs(ids) do sum = remove_member(sum, id) end
        if #ids < 128 then break end
    until false
    return sum
end
local function save_total(sum, ttl)
    if redis.call('ZCARD', KEYS[1]) == 0 then
        redis.call('DEL', KEYS[1], KEYS[2], KEYS[3])
        return
    end
    sum = math.max(0, sum)
    local zttl = redis.call('PTTL', KEYS[1])
    local httl = redis.call('PTTL', KEYS[2])
    redis.call('SET', KEYS[3], string.format('%.17g', sum))
    if ttl == 0 and (zttl == -1 or httl == -1) then return end
    ttl = math.max(ttl, zttl, httl, 1)
    redis.call('PEXPIRE', KEYS[1], ttl)
    redis.call('PEXPIRE', KEYS[2], ttl)
    redis.call('PEXPIRE', KEYS[3], ttl)
end
`

var reserveInflightBalanceAggregateScript = redis.NewScript(inflightAggregatePrelude + `
local sum = expire_members(load_total(), tonumber(ARGV[1]))
local previous = 0
local count = redis.call('ZCARD', KEYS[1])
if redis.call('ZSCORE', KEYS[1], ARGV[3]) then
    previous = tonumber(redis.call('HGET', KEYS[2], ARGV[3])) or 0
    count = count - 1
end
local others = math.max(0, sum - previous)
local amount = tonumber(ARGV[4])
if count > 0 and tonumber(ARGV[5]) - others < amount then
    save_total(sum, 0)
    return {0, string.format('%.17g', others), count}
end
redis.call('ZADD', KEYS[1], tonumber(ARGV[2]), ARGV[3])
redis.call('HSET', KEYS[2], ARGV[3], ARGV[4])
save_total(others + amount, tonumber(ARGV[6]))
return {1, string.format('%.17g', others), count}
`)

var reserveInflightScopeAggregateScript = redis.NewScript(inflightAggregatePrelude + `
local sum = expire_members(load_total(), tonumber(ARGV[1]))
local previous = 0
if redis.call('ZSCORE', KEYS[1], ARGV[3]) then
    previous = tonumber(redis.call('HGET', KEYS[2], ARGV[3])) or 0
end
local others = math.max(0, sum - previous)
redis.call('ZADD', KEYS[1], tonumber(ARGV[2]), ARGV[3])
redis.call('HSET', KEYS[2], ARGV[3], ARGV[4])
save_total(others + tonumber(ARGV[4]), tonumber(ARGV[5]))
return string.format('%.17g', others)
`)

var renewInflightBalanceAggregateScript = redis.NewScript(inflightAggregatePrelude + `
local score = redis.call('ZSCORE', KEYS[1], ARGV[1])
if not score then return 0 end
local sum = load_total()
if tonumber(score) <= tonumber(ARGV[4]) then
    sum = remove_member(sum, ARGV[1])
    save_total(sum, 0)
    return 0
end
redis.call('ZADD', KEYS[1], 'XX', tonumber(ARGV[2]), ARGV[1])
save_total(sum, tonumber(ARGV[3]))
return 1
`)

var releaseInflightBalanceAggregateScript = redis.NewScript(inflightAggregatePrelude + `
local sum = remove_member(load_total(), ARGV[1])
save_total(sum, 0)
return 1
`)
