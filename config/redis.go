package config

import "github.com/redis/go-redis/v9"

// NewRedisClient membuat client Redis khusus rate limiter. Client ini
// terpisah dari koneksi Asynq agar kegagalan salah satu tidak memengaruhi
// yang lain; pembuatan client bersifat lazy dan tidak melakukan ping.
func NewRedisClient() redis.UniversalClient {
	return RedisOpt().MakeRedisClient().(redis.UniversalClient)
}
