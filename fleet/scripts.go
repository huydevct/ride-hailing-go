package fleet

import "go.laravel.com/redis"

// updateLocation stores the newest position. It drops out-of-order and
// too-frequent updates (ADR-011) and only puts available drivers in the
// searchable GEO set. 'recv' is when the last update was accepted (for the
// rate limit), 'seen' when the driver last showed signs of life (heartbeat).
//
// KEYS: driver hash, available geo, heartbeats
// ARGV: id, lat, lng, client ts ms, heading, speed, server now ms, min interval ms
var updateLocation = redis.NewScript(`
local last = tonumber(redis.call('HGET', KEYS[1], 'ts') or '0')
if tonumber(ARGV[4]) <= last then
  return {-1, '', ''}
end
local accepted = tonumber(redis.call('HGET', KEYS[1], 'recv') or '0')
if tonumber(ARGV[7]) - accepted < tonumber(ARGV[8]) then
  return {-2, '', ''}
end
redis.call('HSET', KEYS[1], 'lat', ARGV[2], 'lng', ARGV[3], 'ts', ARGV[4], 'heading', ARGV[5], 'speed', ARGV[6], 'recv', ARGV[7], 'seen', ARGV[7])
redis.call('ZADD', KEYS[3], ARGV[7], ARGV[1])
local status = redis.call('HGET', KEYS[1], 'status') or 'offline'
if status == 'available' then
  redis.call('GEOADD', KEYS[2], ARGV[3], ARGV[2], ARGV[1])
end
return {1, status, redis.call('HGET', KEYS[1], 'trip') or ''}
`)

// goOnline marks a driver available, unless they are already busy.
//
// KEYS: driver hash, available geo, heartbeats
// ARGV: id, server now ms, rating, acceptance rate
var goOnline = redis.NewScript(`
local status = redis.call('HGET', KEYS[1], 'status') or 'offline'
if status == 'reserved' or status == 'on_trip' then
  return status
end
redis.call('HSET', KEYS[1], 'status', 'available', 'rating', ARGV[3], 'accept', ARGV[4], 'seen', ARGV[2])
redis.call('ZADD', KEYS[3], ARGV[2], ARGV[1])
local lat = redis.call('HGET', KEYS[1], 'lat')
if lat then
  redis.call('GEOADD', KEYS[2], redis.call('HGET', KEYS[1], 'lng'), lat, ARGV[1])
end
return 'available'
`)

// goOffline takes an available driver out of search. Busy drivers stay busy.
//
// KEYS: driver hash, available geo
// ARGV: id
var goOffline = redis.NewScript(`
local status = redis.call('HGET', KEYS[1], 'status') or 'offline'
if status == 'reserved' or status == 'on_trip' then
  return status
end
redis.call('HSET', KEYS[1], 'status', 'offline')
redis.call('ZREM', KEYS[2], ARGV[1])
return 'offline'
`)

// reserve atomically moves a driver from available to reserved for one trip
// and returns a fencing token, or 0 when someone else got there first (ADR-004).
//
// KEYS: driver hash, available geo, reservations
// ARGV: id, trip id, reserved-until ms
var reserve = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'status') ~= 'available' then
  return 0
end
local fence = redis.call('HINCRBY', KEYS[1], 'fence', 1)
redis.call('HSET', KEYS[1], 'status', 'reserved', 'trip', ARGV[2])
redis.call('ZREM', KEYS[2], ARGV[1])
redis.call('ZADD', KEYS[3], ARGV[3], ARGV[1])
return fence
`)

// assign turns a reservation into an assignment, but only for the holder of
// the current fence: a stale accept after the reservation lapsed fails.
//
// KEYS: driver hash, reservations
// ARGV: id, trip id, fence
var assign = redis.NewScript(`
local d = redis.call('HMGET', KEYS[1], 'status', 'trip', 'fence')
if d[1] ~= 'reserved' or d[2] ~= ARGV[2] or d[3] ~= ARGV[3] then
  return 0
end
redis.call('HSET', KEYS[1], 'status', 'on_trip')
redis.call('ZREM', KEYS[2], ARGV[1])
return 1
`)

// release frees a driver held for a trip, reserved or on it, and makes them
// searchable again. A fence of 0 skips the fence check (trip ended).
//
// KEYS: driver hash, available geo, reservations
// ARGV: id, trip id, fence
var release = redis.NewScript(`
local d = redis.call('HMGET', KEYS[1], 'status', 'trip', 'fence', 'lat', 'lng')
if (d[1] ~= 'reserved' and d[1] ~= 'on_trip') or d[2] ~= ARGV[2] then
  return 0
end
if ARGV[3] ~= '0' and d[3] ~= ARGV[3] then
  return 0
end
redis.call('HSET', KEYS[1], 'status', 'available')
redis.call('HDEL', KEYS[1], 'trip')
redis.call('ZREM', KEYS[3], ARGV[1])
if d[4] then
  redis.call('GEOADD', KEYS[2], d[5], d[4], ARGV[1])
end
return 1
`)

// expire takes a driver whose heartbeat stopped out of search.
//
// KEYS: driver hash, available geo, heartbeats
// ARGV: id, cutoff ms
var expire = redis.NewScript(`
local seen = tonumber(redis.call('HGET', KEYS[1], 'seen') or '0')
if seen >= tonumber(ARGV[2]) then
  return 0
end
redis.call('ZREM', KEYS[3], ARGV[1])
if redis.call('HGET', KEYS[1], 'status') == 'available' then
  redis.call('HSET', KEYS[1], 'status', 'offline')
  redis.call('ZREM', KEYS[2], ARGV[1])
  return 1
end
return 0
`)
