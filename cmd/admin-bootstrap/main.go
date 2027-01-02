package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/mail"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/term"

	"nexus/internal/admin"
	"nexus/internal/config"
	"nexus/internal/store"
)

func prompt(out io.Writer, read func() ([]byte, error)) ([]byte, error) {
	for {
		fmt.Fprint(out, "New password (12-72 bytes, typing is hidden): ")
		pass, err := read()
		fmt.Fprintln(out)
		if err != nil {
			return nil, errors.New("Cannot read password. Run this command in an interactive PowerShell terminal")
		}
		if len(pass) >= 12 && len(pass) <= 72 {
			return pass, nil
		}
		fmt.Fprintln(out, "Password must be 12-72 bytes. Try again (12-72 ASCII characters).")
	}
}

func main() {
	log.SetFlags(0)
	check := len(os.Args) == 2 && os.Args[1] == "-check"
	reset := len(os.Args) == 2 && os.Args[1] == "-reset-password"
	if len(os.Args) > 1 && !check && !reset {
		log.Fatal("Usage: go run ./cmd/admin-bootstrap [-check | -reset-password]")
	}
	if config.LoadEnv() != nil {
		log.Fatal("Check .env")
	}
	if reset {
		if err := recoverAccount(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if check {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		db, err := store.NewPostgres(ctx)
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		var count int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM administrators WHERE active AND role='admin'").Scan(&count); err != nil {
			log.Fatal(databaseMessage(err))
		}
		fmt.Println("Active administrator count:", count)
		return
	}
	email := strings.ToLower(strings.TrimSpace(os.Getenv("ADMIN_EMAIL")))
	name := strings.TrimSpace(os.Getenv("ADMIN_NAME"))
	role := os.Getenv("ADMIN_ROLE")
	if role == "" {
		role = "admin"
	}
	a, e := mail.ParseAddress(email)
	if e != nil || a.Address != email || name == "" || len(email) > 254 || len(name) > 100 || (role != "viewer" && role != "admin") {
		log.Fatal("Check ADMIN_EMAIL, ADMIN_NAME and ADMIN_ROLE")
	}
	pass := []byte(os.Getenv("ADMIN_PASSWORD"))
	if len(pass) == 0 {
		pass, e = prompt(os.Stderr, func() ([]byte, error) {
			return term.ReadPassword(int(os.Stdin.Fd()))
		})
		if e != nil {
			log.Fatal(e)
		}
	}
	hash, e := admin.Password(string(pass))
	if e != nil {
		log.Fatal("Check ADMIN_PASSWORD. Use 12-72 bytes or unset it to type the password interactively.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, e := store.NewPostgres(ctx)
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec(ctx, "INSERT INTO administrators(email,display_name,role,password_hash) VALUES($1,$2,$3,$4)", email, name, role, hash)
	if e != nil {
		log.Fatal(databaseMessage(e))
	}
	log.Print("Account created")
}

func databaseMessage(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505":
			return "This email already has an account. Sign in at http://localhost:3000/login. No password was changed."
		case "42P01", "42703":
			return "Administrator schema missing. Check DATABASE_URL and run go run ./cmd/migrate up"
		case "42501":
			return "The database user lacks permission to access administrator records."
		}
	}
	return "Administrator database operation failed. Check PostgreSQL and go run ./cmd/migrate version"
}
