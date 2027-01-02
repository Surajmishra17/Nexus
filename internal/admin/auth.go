package admin

import (
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"nexus/internal/auth"
	"strings"
)

type account struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

func Password(p string) (string, error) {
	if len(p) < 12 || len(p) > 72 {
		return "", invalid
	}
	h, e := bcrypt.GenerateFromPassword([]byte(p), 12)
	return string(h), e
}

var dummy, _ = Password(rand.Text())

func (q *request) str(k string) string { v, _ := q.body[k].(string); return v }
func (q *request) login() (any, error) {
	if len(q.body) != 2 || len(q.str("password")) > 72 {
		return nil, unauthorized
	}
	var hash string
	e := q.QueryRow(q, "SELECT id,password_hash FROM administrators WHERE email=$1 AND active FOR UPDATE", strings.ToLower(strings.TrimSpace(q.str("email")))).Scan(&q.user.ID, &hash)
	if errors.Is(e, pgx.ErrNoRows) {
		hash = dummy
	} else if e != nil {
		return nil, e
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(q.str("password"))) != nil || e != nil {
		return nil, unauthorized
	}
	token := rand.Text() + rand.Text()
	if _, e = q.Exec(q, "UPDATE administrators SET last_login_at=now() WHERE id=$1", q.user.ID); e != nil {
		return nil, e
	}
	if _, e = q.Exec(q, "UPDATE admin_sessions SET revoked_at=now() WHERE token_hash=$1 AND revoked_at IS NULL", q.token); e != nil {
		return nil, e
	}
	if _, e = q.Exec(q, "INSERT INTO admin_sessions(administrator_id,token_hash,expires_at) VALUES($1,$2,now()+interval '8 hours')", q.user.ID, auth.HashAPIKey(token)); e != nil {
		return nil, e
	}
	return object{"token": token}, q.audit("login", fmt.Sprint(q.user.ID), nil, nil)
}
func (q *request) identify(lock bool) error {
	sql := `SELECT a.id,a.display_name,a.email,a.role FROM administrators a JOIN admin_sessions s ON a.id=s.administrator_id WHERE a.active AND s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>now() AND a.role IN ('admin','viewer')`
	if lock {
		sql += " FOR UPDATE OF a,s"
	}
	u := &q.user
	e := q.QueryRow(q, sql, q.token).Scan(&u.ID, &u.Name, &u.Email, &u.Role)
	if errors.Is(e, pgx.ErrNoRows) {
		return unauthorized
	}
	return e
}
func (q *request) logout() error {
	if len(q.body) != 0 {
		return invalid
	}
	_, e := q.Exec(q, "UPDATE admin_sessions SET revoked_at=now() WHERE token_hash=$1", q.token)
	if e != nil {
		return e
	}
	return q.audit("logout", fmt.Sprint(q.user.ID), nil, nil)
}
func (q *request) change() error {
	var hash string
	if e := q.QueryRow(q, "SELECT password_hash FROM administrators WHERE id=$1", q.user.ID).Scan(&hash); e != nil {
		return e
	}
	if len(q.body) != 2 || len(q.str("current")) > 72 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(q.str("current"))) != nil {
		return invalid
	}
	next, e := Password(q.str("password"))
	if e != nil {
		return e
	}
	if _, e = q.Exec(q, "UPDATE administrators SET password_hash=$1,password_changed_at=now(),updated_at=now() WHERE id=$2", next, q.user.ID); e != nil {
		return e
	}
	if _, e = q.Exec(q, "UPDATE admin_sessions SET revoked_at=now() WHERE administrator_id=$1 AND revoked_at IS NULL", q.user.ID); e != nil {
		return e
	}
	return q.audit("password changed", fmt.Sprint(q.user.ID), nil, nil)
}
