package admin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"nexus/internal/auth"
	"os"
	"strings"
	"sync"
	"time"
)

type object = map[string]any
type problem struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (p problem) Error() string { return p.Message }

var invalid = problem{422, "invalid", "Check required fields and allowed values"}
var unauthorized = problem{401, "unauthorized", "Invalid credentials or expired session"}
var forbidden = problem{403, "forbidden", "Access denied"}
var missing = problem{404, "missing", "Resource not found"}
var conflict = problem{409, "conflict", "Record changed. Reload before editing."}

func failure(e error) problem {
	var p problem
	if errors.As(e, &p) {
		return p
	}
	if errors.Is(e, pgx.ErrNoRows) {
		return missing
	}
	var db *pgconn.PgError
	if errors.As(e, &db) {
		switch db.Code {
		case "23505":
			return problem{409, "duplicate", "Name or mapping already exists"}
		case "23503":
			return problem{409, "reference", "Check references or remove dependent records first"}
		case "23502", "23514", "22P02", "22003", "22007", "22008", "22023":
			return invalid
		}
	}
	return problem{503, "unavailable", "Service unavailable"}
}

type server struct {
	db           *pgxpool.Pool
	origin, prom string
	mu           sync.Mutex
	until        time.Time
	attempts     int
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func New(db *pgxpool.Pool) http.Handler {
	return &server{db: db, origin: env("CONSOLE_ORIGIN", "http://localhost:3000"), prom: env("PROMETHEUS_URL", "http://127.0.0.1:9090")}
}

type request struct {
	context.Context
	pgx.Tx
	user                             account
	rid, token, kind, id, op, method string
	body                             object
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
	defer cancel()
	q := &request{Context: ctx, rid: rand.Text(), method: r.Method}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Request-ID", q.rid)
	v, e := s.handle(q, r)
	code := 200
	if e != nil {
		p := failure(e)
		code = p.Status
		v = object{"error": p}
	} else {
		if r.Method == "POST" && q.kind != "auth" && q.op == "" {
			code = 201
		}
		v = object{"data": v}
	}
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func (s *server) handle(q *request, r *http.Request) (any, error) {
	path, ok := strings.CutPrefix(r.URL.Path, "/admin/v1/")
	parts := strings.Split(path, "/")
	if !ok || len(parts) > 3 {
		return nil, missing
	}
	q.kind = parts[0]
	if len(parts) > 1 {
		q.id = parts[1]
		if q.id == "" {
			return nil, missing
		}
	}
	if len(parts) == 3 {
		q.op = parts[2]
		if q.op == "" {
			return nil, missing
		}
	}
	write := r.Method != "GET"
	if write {
		if r.Method != "POST" && r.Method != "PATCH" && r.Method != "DELETE" {
			return nil, problem{405, "method", "Unsupported method"}
		}
		if r.Header.Get("Origin") != s.origin || r.Header.Get("X-Nexus-CSRF") != "1" || r.Header.Get("Content-Type") != "application/json" {
			return nil, forbidden
		}
		d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32768))
		d.UseNumber()
		if d.Decode(&q.body) != nil || q.body == nil || d.Decode(new(any)) != io.EOF {
			return nil, problem{400, "body", "Expected a JSON object up to 32 KiB"}
		}
	}
	login := path == "auth/login" && r.Method == "POST"
	token, has := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if login {
		if !s.allow() {
			return nil, problem{429, "limit", "Try again in one minute"}
		}
	} else if !has || token == "" {
		return nil, unauthorized
	}
	q.token = auth.HashAPIKey(token)
	var result any
	err := pgx.BeginFunc(q, s.db, func(tx pgx.Tx) error {
		q.Tx = tx
		if login {
			var e error
			result, e = q.login()
			return e
		}
		if e := q.identify(write); e != nil {
			return e
		}
		if path == "auth/me" && !write {
			result = q.user
			return nil
		}
		if path == "auth/logout" && r.Method == "POST" {
			return q.logout()
		}
		if path == "auth/change-password" && r.Method == "POST" {
			return q.change()
		}
		if write && q.user.Role != "admin" {
			return forbidden
		}
		if !write && path == "metrics/overview" {
			return nil
		}
		if !write && path == "overview" {
			return tx.QueryRow(q, `SELECT jsonb_build_object('clients',(SELECT count(*) FROM clients WHERE active),'saved',COALESCE(max(id),0)) FROM audit_logs WHERE resource_type IN ('routes','backends','plans')`).Scan(&result)
		}
		var e error
		if write {
			result, e = q.mutate()
		} else {
			result, e = q.read(r.URL.Query())
		}
		return e
	})
	if err == nil && path == "metrics/overview" && !write {
		return s.metrics(q.Context, r.URL.Query())
	}
	return result, err
}
func (s *server) allow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().After(s.until) {
		s.until = time.Now().Add(time.Minute)
		s.attempts = 0
	}
	s.attempts++
	return s.attempts <= 20
}
func (q *request) audit(action, id string, before, after any) error {
	_, e := q.Exec(q, `INSERT INTO audit_logs(administrator_id,action,resource_type,resource_id,sanitized_old_value,sanitized_new_value,request_id) VALUES($1,$2,$3,$4,$5,$6,$7)`, q.user.ID, action, q.kind, id, before, after, q.rid)
	return e
}
