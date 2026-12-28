package ratelimiter

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestDistributedTokenBucket(t *testing.T) {

	addr := os.Getenv("REDIS_TEST_ADDR")

	if addr == "" {
		t.Skip("REDIS_TEST_ADDR not configured")
	}

	ctx := context.Background()

	client := redis.NewClient(&redis.Options{
		Addr: addr,
	})
	defer client.Close()

	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}

	// Two independent limiter objects share Redis.
	limiter1, err := NewTokenBucket(client, 10, 0.01)
	if err != nil {
		t.Fatal(err)
	}

	limiter2, err := NewTokenBucket(client, 10, 0.01)
	if err != nil {
		t.Fatal(err)
	}

	key := fmt.Sprintf(
		"test:%d",
		time.Now().UnixNano(),
	)

	defer client.Del(ctx, "nexus:ratelimit:"+key)

	var allowed atomic.Int64
	var wg sync.WaitGroup

	for i := 0; i < 100; i++ {

		limiter := limiter1

		if i%2 == 0 {
			limiter = limiter2
		}

		wg.Add(1)

		go func(tb *TokenBucket) {
			defer wg.Done()

			result, err := tb.Allow(ctx, key)

			if err != nil {
				t.Error(err)
				return
			}

			if result.Allowed {
				allowed.Add(1)
			}
		}(limiter)
	}

	wg.Wait()

	if allowed.Load() != 10 {
		t.Fatalf(
			"expected 10 allowed requests, got %d",
			allowed.Load(),
		)
	}
}

func TestCapacityChange(t *testing.T) {
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("REDIS_TEST_ADDR not configured")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	key := fmt.Sprintf("test:resize:%d", time.Now().UnixNano())
	defer client.Del(ctx, "nexus:ratelimit:"+key)
	for _, step := range []struct {
		capacity  int
		remaining int64
	}{{10, 9}, {4, 3}, {100, 2}} {
		bucket, err := NewTokenBucket(client, step.capacity, 0.01)
		if err != nil {
			t.Fatal(err)
		}
		result, err := bucket.Allow(ctx, key)
		if err != nil || !result.Allowed || result.Remaining != step.remaining {
			t.Fatal(step, result, err)
		}
	}
}
