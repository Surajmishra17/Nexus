
local key = KEYS[1]

local capacity = tonumber(ARGV[1])
local refill_rate = tonumber(ARGV[2])

-- Use Redis server time to avoid differences
-- between gateway instance clocks.
local redis_time = redis.call("TIME")

local now = tonumber(redis_time[1])
    + tonumber(redis_time[2]) / 1000000

-- Retrieve existing bucket state.
local bucket = redis.call(
    "HMGET",
    key,
    "tokens",
    "last_refill"
)

local tokens = tonumber(bucket[1])
local last_refill = tonumber(bucket[2])

-- Initialize a new bucket.
if tokens == nil then
    tokens = capacity
    last_refill = now
end

-- Refill tokens based on elapsed time.
local elapsed = math.max(0, now - last_refill)

tokens = math.min(
    capacity,
    tokens + elapsed * refill_rate
)

local allowed = 0
local retry_after = 0

-- Consume one token if available.
if tokens >= 1 then
    tokens = tokens - 1
    allowed = 1
else
    retry_after = math.ceil(
        (1 - tokens) / refill_rate
    )
end

-- Persist updated bucket state.
redis.call(
    "HSET",
    key,
    "tokens", tostring(tokens),
    "last_refill", tostring(
        math.max(now, last_refill)
    )
)

-- Remove inactive buckets automatically.
local ttl = math.ceil(
    capacity / refill_rate * 2
)

redis.call("EXPIRE", key, ttl)

return {
    allowed,
    math.floor(tokens),
    retry_after
}
