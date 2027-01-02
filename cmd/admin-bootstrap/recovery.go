package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/term"

	"nexus/internal/admin"
	"nexus/internal/store"
)

func confirmedPassword(out io.Writer, read func() ([]byte, error)) (string, error) {
	for {
		pass, err := prompt(out, read)
		if err != nil {
			return "", err
		}
		fmt.Fprint(out, "Repeat new password (hidden): ")
		again, err := read()
		fmt.Fprintln(out)
		if err != nil {
			return "", errors.New("Could not read confirmation. Nothing changed.")
		}
		if bytes.Equal(pass, again) {
			return admin.Password(string(pass))
		}
		fmt.Fprintln(out, "Passwords did not match. Try again.")
	}
}

func recoverAccount() error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("Run recovery in an interactive terminal.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := store.NewPostgres(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	var id int64
	var email string
	var changed time.Time
	var count int
	err = db.QueryRow(ctx, "SELECT id,email,password_changed_at,count(*) OVER() FROM administrators WHERE active AND role='admin' LIMIT 1").Scan(&id, &email, &changed, &count)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("No active administrator found.")
	}
	if err != nil {
		return errors.New(databaseMessage(err))
	}
	if count > 1 {
		fmt.Print("Enter your administrator email: ")
		if _, err := fmt.Scanln(&email); err != nil {
			return errors.New("Email required.")
		}
		email = strings.ToLower(email)
		if err := db.QueryRow(ctx, "SELECT id,password_changed_at FROM administrators WHERE email=$1 AND active AND role='admin'", email).Scan(&id, &changed); err != nil {
			return errors.New("Could not find active administrator.")
		}
	}
	cancel()
	fmt.Println("Nexus Console - reset password for", email)
	fmt.Println("This signs this account out on all devices. Press Ctrl+C to cancel.")
	hash, err := confirmedPassword(os.Stderr, func() ([]byte, error) { return term.ReadPassword(fd) })
	if err != nil {
		return err
	}
	write, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	err = pgx.BeginFunc(write, db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(write, "UPDATE administrators SET password_hash=$1,password_changed_at=clock_timestamp(),updated_at=now() WHERE id=$2 AND email=$3 AND active AND role='admin' AND password_changed_at=$4", hash, id, email, changed)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("account changed")
		}
		if _, err := tx.Exec(write, "UPDATE admin_sessions SET revoked_at=now() WHERE administrator_id=$1 AND revoked_at IS NULL", id); err != nil {
			return err
		}
		_, err = tx.Exec(write, "INSERT INTO audit_logs(action,resource_type,resource_id,request_id) VALUES('local password recovery','auth',$1,$2)", fmt.Sprint(id), rand.Text())
		return err
	})
	if err != nil {
		return errors.New("Could not confirm reset. Check the database connection and retry.")
	}
	fmt.Println("Password reset complete. Sign in at http://localhost:3000/login with", email)
	return nil
}
