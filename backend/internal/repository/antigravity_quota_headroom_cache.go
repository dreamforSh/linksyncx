package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// antigravityQuotaKeyPrefix 是 Antigravity 额度余量快照的热存储键：antigravity:quota:{account_id}。
const antigravityQuotaKeyPrefix = "antigravity:quota:"

func antigravityQuotaKey(accountID int64) string {
	return fmt.Sprintf("%s%d", antigravityQuotaKeyPrefix, accountID)
}

type antigravityQuotaHeadroomCache struct {
	rdb *redis.Client
}

// NewAntigravityQuotaHeadroomCache 创建 Antigravity 额度余量快照热存储（多实例共享）。
func NewAntigravityQuotaHeadroomCache(rdb *redis.Client) service.AntigravityQuotaHeadroomCache {
	return &antigravityQuotaHeadroomCache{rdb: rdb}
}

func (c *antigravityQuotaHeadroomCache) SetAntigravityQuotaHeadroom(ctx context.Context, accountID int64, payload []byte, ttl time.Duration) error {
	if c == nil || c.rdb == nil || accountID <= 0 {
		return nil
	}
	return c.rdb.Set(ctx, antigravityQuotaKey(accountID), payload, ttl).Err()
}

func (c *antigravityQuotaHeadroomCache) GetAntigravityQuotaHeadroom(ctx context.Context, accountIDs []int64) (map[int64][]byte, error) {
	out := make(map[int64][]byte, len(accountIDs))
	if c == nil || c.rdb == nil || len(accountIDs) == 0 {
		return out, nil
	}
	keys := make([]string, len(accountIDs))
	for i, id := range accountIDs {
		keys[i] = antigravityQuotaKey(id)
	}
	values, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return out, err
	}
	for i, value := range values {
		switch v := value.(type) {
		case string:
			out[accountIDs[i]] = []byte(v)
		case []byte:
			out[accountIDs[i]] = v
		}
	}
	return out, nil
}

// antigravityModelEnumsKey 保存模型占位枚举表（全局一份）。
const antigravityModelEnumsKey = "antigravity:model_enums"

func (c *antigravityQuotaHeadroomCache) SetAntigravityModelEnums(ctx context.Context, payload []byte, ttl time.Duration) error {
	if c == nil || c.rdb == nil {
		return nil
	}
	return c.rdb.Set(ctx, antigravityModelEnumsKey, payload, ttl).Err()
}

func (c *antigravityQuotaHeadroomCache) GetAntigravityModelEnums(ctx context.Context) ([]byte, error) {
	if c == nil || c.rdb == nil {
		return nil, nil
	}
	raw, err := c.rdb.Get(ctx, antigravityModelEnumsKey).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	return raw, err
}

func antigravityUsageKey(accountID int64) string {
	return fmt.Sprintf("antigravity:usage:%d", accountID)
}

func (c *antigravityQuotaHeadroomCache) SetAntigravityUsage(ctx context.Context, accountID int64, payload []byte, ttl time.Duration) error {
	if c == nil || c.rdb == nil || accountID <= 0 {
		return nil
	}
	return c.rdb.Set(ctx, antigravityUsageKey(accountID), payload, ttl).Err()
}

func (c *antigravityQuotaHeadroomCache) GetAntigravityUsage(ctx context.Context, accountID int64) ([]byte, error) {
	if c == nil || c.rdb == nil || accountID <= 0 {
		return nil, nil
	}
	raw, err := c.rdb.Get(ctx, antigravityUsageKey(accountID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	return raw, err
}
