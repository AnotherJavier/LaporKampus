package middleware

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"

	"github.com/vyerru/lapor-kampus/helper"
)

// Nama policy rate limit. Nilai ini menjadi bagian key Redis sehingga harus
// stabil antar-deploy.
const (
	RateLimitGlobalAuth   = "global_auth"
	RateLimitGlobalUnauth = "global_unauth"
	RateLimitLogin        = "login"
	RateLimitRegister     = "register"
	RateLimitRefresh      = "refresh"
	RateLimitWrite        = "write"
	RateLimitMessage      = "message"
	RateLimitCSAT         = "csat"
	RateLimitNotification = "notification"
)

// RateLimitConfig adalah kebijakan rate limit yang dapat diubah lewat env.
// Batas granular yang tidak disebut kontrak tetap memakai nilai default.
type RateLimitConfig struct {
	Enabled            bool
	GlobalAuthPerMin   int
	GlobalUnauthPerMin int
	LoginPerMin        int
	RegisterPerHour    int
	RefreshPerMin      int
	WritePerMin        int
	MessagePerMin      int
	CSATPerMin         int
	NotificationPerMin int
	TrustedProxies     []string
	RedisTimeout       time.Duration
}

// RateLimitConfigFromEnv membaca konfigurasi F13 dari environment. Nilai
// invalid atau <= 0 jatuh ke default agar aplikasi tetap hidup.
func RateLimitConfigFromEnv() RateLimitConfig {
	return RateLimitConfig{
		Enabled:            envBool("RATE_LIMIT_ENABLED", true),
		GlobalAuthPerMin:   envInt("RATE_LIMIT_GLOBAL_PER_MIN", 300),
		GlobalUnauthPerMin: envInt("RATE_LIMIT_UNAUTH_PER_MIN", 60),
		LoginPerMin:        envInt("RATE_LIMIT_LOGIN_PER_MIN", 5),
		RegisterPerHour:    envInt("RATE_LIMIT_REGISTER_PER_HOUR", 3),
		RefreshPerMin:      envInt("RATE_LIMIT_REFRESH_PER_MIN", 30),
		WritePerMin:        envInt("RATE_LIMIT_WRITE_PER_MIN", 60),
		MessagePerMin:      envInt("RATE_LIMIT_MESSAGE_PER_MIN", 30),
		CSATPerMin:         envInt("RATE_LIMIT_CSAT_PER_MIN", 5),
		NotificationPerMin: envInt("RATE_LIMIT_NOTIFICATION_PER_MIN", 120),
		TrustedProxies:     splitCSV(os.Getenv("TRUSTED_PROXIES")),
		RedisTimeout:       250 * time.Millisecond,
	}
}

type rateLimitPolicy struct {
	name   string
	limit  int
	window time.Duration
	byUser bool
}

// RateLimiter membatasi request dengan fixed window Redis yang atomik.
// Semua kegagalan Redis bersifat fail-open: ketersediaan layanan lebih
// penting daripada penegakan limit.
type RateLimiter struct {
	client   redis.UniversalClient
	jwt      *helper.JWTManager
	logger   *slog.Logger
	cfg      RateLimitConfig
	policies map[string]rateLimitPolicy
	trusted  []*net.IPNet
	now      func() time.Time
}

// NewRateLimiter merakit limiter. client boleh nil untuk pengujian; limiter
// akan fail-open bila Redis tidak dapat dihubungi.
func NewRateLimiter(
	client redis.UniversalClient,
	jwt *helper.JWTManager,
	logger *slog.Logger,
	cfg RateLimitConfig,
) *RateLimiter {
	if cfg.RedisTimeout <= 0 {
		cfg.RedisTimeout = 250 * time.Millisecond
	}

	trusted := parseTrustedProxies(cfg.TrustedProxies)
	if logger != nil && len(cfg.TrustedProxies) > 0 && len(trusted) == 0 {
		logger.Warn("rate_limit_trusted_proxies_invalid",
			slog.String("value", strings.Join(cfg.TrustedProxies, ",")))
	}

	return &RateLimiter{
		client: client,
		jwt:    jwt,
		logger: logger,
		cfg:    cfg,
		policies: map[string]rateLimitPolicy{
			RateLimitGlobalAuth:   {name: RateLimitGlobalAuth, limit: cfg.GlobalAuthPerMin, window: time.Minute, byUser: true},
			RateLimitGlobalUnauth: {name: RateLimitGlobalUnauth, limit: cfg.GlobalUnauthPerMin, window: time.Minute},
			RateLimitLogin:        {name: RateLimitLogin, limit: cfg.LoginPerMin, window: time.Minute},
			RateLimitRegister:     {name: RateLimitRegister, limit: cfg.RegisterPerHour, window: time.Hour},
			RateLimitRefresh:      {name: RateLimitRefresh, limit: cfg.RefreshPerMin, window: time.Minute},
			RateLimitWrite:        {name: RateLimitWrite, limit: cfg.WritePerMin, window: time.Minute, byUser: true},
			RateLimitMessage:      {name: RateLimitMessage, limit: cfg.MessagePerMin, window: time.Minute, byUser: true},
			RateLimitCSAT:         {name: RateLimitCSAT, limit: cfg.CSATPerMin, window: time.Minute, byUser: true},
			RateLimitNotification: {name: RateLimitNotification, limit: cfg.NotificationPerMin, window: time.Minute, byUser: true},
		},
		trusted: trusted,
		now:     time.Now,
	}
}

// Global membatasi seluruh request API. Request dengan access token valid
// dihitung per user; sisanya per IP. /health dan /readyz dikecualikan.
func (r *RateLimiter) Global() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if r == nil || !r.cfg.Enabled {
			return c.Next()
		}
		if c.Method() == fiber.MethodOptions || isRateLimitExempt(c.Path()) {
			return c.Next()
		}

		policy := r.policies[RateLimitGlobalUnauth]
		identity := "ip:" + r.clientIP(c)
		if userID, ok := r.authenticatedUserID(c); ok {
			policy = r.policies[RateLimitGlobalAuth]
			identity = "user:" + strconv.Itoa(userID)
		}

		return r.enforce(c, policy, identity)
	}
}

// Policy mengembalikan middleware untuk satu kebijakan granular. Pemanggil
// harus memasangnya setelah RequireAuth bila policy memakai identitas user.
func (r *RateLimiter) Policy(name string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if r == nil || !r.cfg.Enabled {
			return c.Next()
		}
		policy, ok := r.policies[name]
		if !ok {
			return c.Next()
		}

		identity := "ip:" + r.clientIP(c)
		if policy.byUser {
			if user, ok := helper.CurrentUser(c); ok && user.UserID > 0 {
				identity = "user:" + strconv.Itoa(user.UserID)
			}
		}

		return r.enforce(c, policy, identity)
	}
}

func (r *RateLimiter) enforce(c *fiber.Ctx, policy rateLimitPolicy, identity string) error {
	if policy.limit <= 0 || policy.window <= 0 {
		return c.Next()
	}

	now := r.now().UTC()
	windowStart := now.Truncate(policy.window)
	windowEnd := windowStart.Add(policy.window)
	ttl := windowEnd.Sub(now)
	if ttl <= 0 {
		ttl = policy.window
	}

	key := fmt.Sprintf("rl:%s:%s:%d", policy.name, identity, windowStart.Unix())
	ctx, cancel := context.WithTimeout(c.UserContext(), r.cfg.RedisTimeout)
	defer cancel()

	count, ttlMillis, err := r.increment(ctx, key, ttl)
	if err != nil {
		if r.logger != nil {
			r.logger.Warn("rate_limit_redis_error",
				slog.String("policy", policy.name),
				slog.String("error", err.Error()))
		}
		// Fail-open: Redis bermasalah tidak boleh mematikan API.
		return c.Next()
	}

	remaining := policy.limit - int(count)
	if remaining < 0 {
		remaining = 0
	}
	c.Set("X-RateLimit-Limit", strconv.Itoa(policy.limit))
	c.Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
	c.Set("X-RateLimit-Reset", strconv.FormatInt(windowEnd.Unix(), 10))

	if count > int64(policy.limit) {
		retryAfter := int(math.Ceil(float64(ttlMillis) / 1000))
		if retryAfter < 1 {
			retryAfter = 1
		}
		c.Set("Retry-After", strconv.Itoa(retryAfter))
		return helper.RateLimited(
			"terlalu banyak permintaan, coba lagi dalam " + strconv.Itoa(retryAfter) + " detik")
	}

	return c.Next()
}

// rateLimitScript menginkremen counter dan memasang TTL hanya saat key baru
// dibuat. TTL dihitung sampai akhir window agar reset tepat di batas window.
var rateLimitScript = redis.NewScript(`
local current = redis.call('INCR', KEYS[1])
if current == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
local ttl = redis.call('PTTL', KEYS[1])
return {current, ttl}
`)

func (r *RateLimiter) increment(ctx context.Context, key string, ttl time.Duration) (int64, int64, error) {
	if r.client == nil {
		return 0, 0, errors.New("redis client tidak tersedia")
	}

	ttlMillis := ttl.Milliseconds()
	if ttlMillis < 1 {
		ttlMillis = 1
	}

	result, err := rateLimitScript.Run(ctx, r.client, []string{key}, ttlMillis).Result()
	if err != nil {
		return 0, 0, err
	}

	values, ok := result.([]any)
	if !ok || len(values) != 2 {
		return 0, 0, fmt.Errorf("hasil rate limit tidak dikenali: %T", result)
	}
	count, ok := values[0].(int64)
	if !ok {
		return 0, 0, fmt.Errorf("counter rate limit bukan integer: %T", values[0])
	}
	remainingTTL, ok := values[1].(int64)
	if !ok {
		return 0, 0, fmt.Errorf("ttl rate limit bukan integer: %T", values[1])
	}

	return count, remainingTTL, nil
}

func (r *RateLimiter) authenticatedUserID(c *fiber.Ctx) (int, bool) {
	if user, ok := helper.CurrentUser(c); ok && user.UserID > 0 {
		return user.UserID, true
	}
	if r.jwt == nil {
		return 0, false
	}

	token, err := bearerToken(c)
	if err != nil {
		return 0, false
	}
	user, err := r.jwt.Parse(token)
	if err != nil || user.UserID <= 0 {
		return 0, false
	}
	return user.UserID, true
}

func (r *RateLimiter) clientIP(c *fiber.Ctx) string {
	remote := c.IP()
	if len(r.trusted) == 0 || !r.isTrustedProxy(remote) {
		return remote
	}

	forwarded := c.Get(fiber.HeaderXForwardedFor)
	if forwarded == "" {
		return remote
	}

	first := strings.TrimSpace(strings.Split(forwarded, ",")[0])
	if net.ParseIP(first) == nil {
		return remote
	}
	return first
}

func (r *RateLimiter) isTrustedProxy(value string) bool {
	ip := net.ParseIP(value)
	if ip == nil {
		if host, _, err := net.SplitHostPort(value); err == nil {
			ip = net.ParseIP(host)
		}
	}
	if ip == nil {
		return false
	}
	for _, network := range r.trusted {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func parseTrustedProxies(values []string) []*net.IPNet {
	networks := make([]*net.IPNet, 0, len(values))
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.Contains(raw, "/") {
			_, network, err := net.ParseCIDR(raw)
			if err == nil {
				networks = append(networks, network)
			}
			continue
		}
		ip := net.ParseIP(raw)
		if ip == nil {
			continue
		}
		bits := 128
		if v4 := ip.To4(); v4 != nil {
			ip = v4
			bits = 32
		}
		networks = append(networks, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	return networks
}

func isRateLimitExempt(path string) bool {
	path = strings.TrimRight(path, "/")
	switch path {
	case "/api/v1/health", "/api/v1/readyz", "/health", "/readyz":
		return true
	default:
		return false
	}
}

func envInt(name string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func envBool(name string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(name)))
	if raw == "" {
		return fallback
	}
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func splitCSV(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}
