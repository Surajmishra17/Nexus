package main

import (
	"context"
	"log"
	"os"

	"nexus/internal/config"
	"nexus/internal/store"
)

func main() {
	if err := config.LoadEnv(); err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	pool, err := store.NewPostgres(ctx)
	if err != nil {
		log.Fatal(err)
	}
	err = store.Seed(ctx, pool, os.Getenv("NEXUS_FREE_KEY_HASH"), os.Getenv("NEXUS_PREMIUM_KEY_HASH"))
	pool.Close()
	if err != nil {
		log.Fatal(err)
	}
	log.Print("Seed complete")
}
