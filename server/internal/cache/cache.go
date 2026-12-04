// Package cache provides the Redis client used for hot last-position and the live bus.
package cache

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// New parses a redis URL and returns a connected client.
func New(ctx context.Context, redisURL string) (*redis.Client, error) {
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	c := redis.NewClient(opt)
	if err := c.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("redis ping: %w", err)
	}
	return c, nil
}
