package main

import (
	"context"
	"log"
	"net/http"
	"nexus/internal/admin"
	"nexus/internal/config"
	"nexus/internal/store"
	"os"
	"time"
)

func main() {
	if config.LoadEnv() != nil {
		log.Fatal("Check .env")
	}
	db, e := store.NewPostgres(context.Background())
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	addr := os.Getenv("ADMIN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:9091"
	}
	s := http.Server{Addr: addr, Handler: admin.New(db), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	log.Println("Management API listening on", addr)
	log.Fatal(s.ListenAndServe())
}
