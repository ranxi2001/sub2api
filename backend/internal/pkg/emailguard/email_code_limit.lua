-- All keys share one slot. Only admissions spend budgets. Redis time lets
-- instances with different clocks agree on the rolling windows.
local cooldown, mailbox, ip, ipTargets, user, userTargets, block, shared, pool, stats = unpack(KEYS)
local id, target, signedIn, purpose = unpack(ARGV)
local window, ipMax, userMax, emailMax, ipDistinct, userDistinct,
      cooldownMS, blockMS, sharedMax, poolMax = unpack(ARGV, 5)
local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)

local function finish(reason)
  -- A broken metrics key must not turn a denial into emergency admission.
  local count = redis.pcall('HINCRBY', stats, purpose .. ':' .. reason, 1)
  if count == 1 then redis.pcall('EXPIRE', stats, 172800) end
  return reason
end

local function size(key, ms)
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now - ms)
  return redis.call('ZCARD', key)
end

local function newTarget(key, cap)
  return size(key, window) >= tonumber(cap) and not redis.call('ZSCORE', key, target)
end

local function charge(key, member, ms)
  redis.call('ZADD', key, now, member)
  redis.call('PEXPIRE', key, ms)
end

-- A transport retry of this reservation returns its first decision without
-- allocating a second slot. A separate click gets a different server nonce.
local prior = redis.call('GET', cooldown)
if prior then
  if prior == id then return 'allowed' end
  if prior == id .. ':reserved' then return 'reserved' end
  return finish('cooldown')
end
if signedIn == '1' and redis.call('EXISTS', block) == 1 then return finish('user_block') end
if size(mailbox, window) >= tonumber(emailMax) then return finish('email_rate') end
if size(ip, window) >= tonumber(ipMax) then return finish('ip_rate') end
if newTarget(ipTargets, ipDistinct) then return finish('ip_distinct') end
if signedIn == '1' then
  -- Only an authenticated actor with multiple prior distinct admissions
  -- can trigger a temporary send restriction. Rejections never extend it.
  if newTarget(userTargets, userDistinct) then
    redis.call('SET', block, '1', 'PX', blockMS)
    return finish('user_distinct')
  end
  if size(user, window) >= tonumber(userMax) then return finish('user_rate') end
end

local bucket, reason = shared, 'allowed'
if size(shared, 60000) >= tonumber(sharedMax) then
  if size(pool, 60000) >= tonumber(poolMax) then return finish('site_burst') end
  bucket, reason = pool, 'reserved'
end
redis.call('SET', cooldown, reason == 'reserved' and id .. ':reserved' or id, 'PX', cooldownMS)
charge(mailbox, id, window)
charge(ip, id, window)
charge(ipTargets, target, window)
if signedIn == '1' then
  charge(user, id, window)
  charge(userTargets, target, window)
end
charge(bucket, id, 60000)
return finish(reason)
