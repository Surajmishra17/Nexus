package ratelimiter

import (
	"context"
	_ "embed"
	"fmt"
	"math"
	"time"

	"github.com/redis/go-redis/v9"

	obs "nexus/internal/observability"
)

//go:embed tokenbucket.lua
var tokenBucketLua string

type TokenBucket struct {
	client     *redis.Client
	capacity   int
	refillRate float64
	script     *redis.Script
}

func NewTokenBucket(
	client *redis.Client,
	capacity int,
	refillRate float64,
) (*TokenBucket, error) {

	if client == nil ||
		capacity <= 0 ||
		refillRate <= 0 ||
		math.IsNaN(refillRate) ||
		math.IsInf(refillRate, 0) {
		return nil, fmt.Errorf(
			"invalid token bucket configuration",
		)
	}

	return &TokenBucket{
		client:     client,
		capacity:   capacity,
		refillRate: refillRate,
		script:     redis.NewScript(tokenBucketLua),
	}, nil
}

func (tb *TokenBucket) Allow(
	ctx context.Context,
	key string,
) (Result, error) {

	start := time.Now()
	values, err := tb.script.Run(
		ctx,
		tb.client,
		[]string{"nexus:ratelimit:" + key},
		tb.capacity,
		tb.refillRate,
	).Int64Slice()

	if x := obs.From(ctx); x != nil {
		x.Metrics.Redis.Observe("token_bucket", start, err)
	}
	if err != nil {
		return Result{}, err
	}

	if len(values) != 3 {
		return Result{}, fmt.Errorf(
			"invalid rate limiter response",
		)
	}

	return Result{
		Allowed:   values[0] == 1,
		Remaining: values[1],
		RetryAfter: time.Duration(values[2]) *
			time.Second,
	}, nil
}
