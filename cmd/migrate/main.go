package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/golang-migrate/migrate/v4"

	"nexus/internal/config"
	"nexus/internal/store"
	"nexus/migrations"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: migrate up|version|down-one")
	}
	if err := config.LoadEnv(); err != nil {
		return err
	}
	pool, err := store.NewPostgres(context.Background())
	if err != nil {
		return err
	}
	defer pool.Close()
	m, err := migrations.Open(pool)
	if err != nil {
		return errors.New("cannot initialize migration tracking")
	}
	defer m.Close()
	switch os.Args[1] {
	case "up":
		err = m.Up()
	case "down-one":
		err = m.Steps(-1)
	case "version":
	default:
		return errors.New("expected up, version or down-one")
	}
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return errors.New("migration failed, inspect version, dependencies and PostgreSQL logs")
	}
	v, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		fmt.Println("No migrations applied")
		return nil
	}
	if err != nil {
		return errors.New("cannot read migration version")
	}
	fmt.Printf("version %d dirty=%t\n", v, dirty)
	return nil
}
