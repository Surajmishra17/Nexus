package tests

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http/httptest"
	"nexus/internal/admin"
	"nexus/internal/auth"
	"nexus/internal/config"
	"strings"
	"testing"
)

func TestConsole(t *testing.T) { withDatabase(t, console) }
func console(t *testing.T, ctx context.Context, db *pgxpool.Pool) {
	t.Setenv("CONSOLE_ORIGIN", "http://localhost:3000")
	t.Setenv("PROMETHEUS_URL", "http://127.0.0.1:1")
	server := admin.New(db)
	password := rand.Text()
	hash, e := admin.Password(password)
	if e != nil {
		t.Fatal(e)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, e := db.Exec(ctx, sql, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO administrators(email,display_name,password_hash,role) VALUES('a@test.org','Test',$1,'admin')", hash)
	token := ""
	call := func(status int, method, path, body string) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, "/admin/v1/"+path, strings.NewReader(body))
		r.Header.Set("Origin", "http://localhost:3000")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Nexus-CSRF", "1")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s expected %d got %d", method, path, status, w.Code)
		}
		if strings.Contains(w.Body.String(), "key_hash") || strings.Contains(w.Body.String(), hash) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("unsafe response")
		}
		var result struct{ Data map[string]any }
		if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
			t.Fatal(e)
		}
		return result.Data
	}
	call(401, "GET", "clients", "")
	login := fmt.Sprintf(`{"email":"a@test.org","password":%q}`, password)
	call(401, "POST", "auth/login", "{}")
	exec("UPDATE administrators SET active=false")
	call(401, "POST", "auth/login", login)
	exec("UPDATE administrators SET active=true")
	signIn := func() { token = call(200, "POST", "auth/login", login)["token"].(string) }
	signIn()
	call(200, "GET", "auth/me", "")
	call(503, "GET", "metrics/overview", "")
	exec("UPDATE administrators SET role='viewer'")
	call(403, "POST", "clients", "{}")
	call(200, "GET", "plans", "")
	exec("UPDATE administrators SET role='admin'")
	plan := call(201, "POST", "plans", `{"name":"team","capacity":5,"refill_rate":1.5,"permissions":[1]}`)
	id := fmt.Sprint(plan["id"])
	call(200, "PATCH", "plans/"+id, `{"version":1,"permissions":[2]}`)
	client := call(201, "POST", "clients", `{"name":"Fixture","plan_id":1}`)["id"].(string)
	call(200, "PATCH", "clients/"+client, `{"version":1,"plan_id":`+id+`}`)
	call(409, "DELETE", "plans/"+id, `{"version":2}`)
	call(409, "PATCH", "clients/"+client, `{"version":1,"active":false}`)
	key := call(201, "POST", "api-keys", `{"name":"fixture","client_id":"`+client+`"}`)
	lookup := func(key map[string]any, ok bool) {
		t.Helper()
		_, e := (auth.PostgresStore{Pool: db}).FindClient(ctx, auth.HashAPIKey(key["key"].(string)))
		if (e == nil) != ok {
			t.Fatal("unexpected credential state")
		}
	}
	lookup(key, true)
	call(200, "PATCH", "clients/"+client, `{"version":2,"active":false}`)
	lookup(key, false)
	call(200, "PATCH", "clients/"+client, `{"version":3,"active":true}`)
	next := call(200, "POST", "api-keys/1/rotate", `{"version":1}`)
	lookup(key, false)
	lookup(next, true)
	call(200, "POST", "api-keys/2/revoke", `{"version":1}`)
	lookup(next, false)
	for _, path := range []string{"audit-logs", "api-keys", "clients?q=fix", "routes", "overview", "backends"} {
		data := fmt.Sprint(call(200, "GET", path, ""))
		for _, raw := range []string{key["key"].(string), next["key"].(string), password, token} {
			if strings.Contains(data, raw) || strings.Contains(data, auth.HashAPIKey(raw)) {
				t.Fatal("leak")
			}
		}
	}
	call(422, "PATCH", "routes/1", `{"version":1,"path_pattern":"/health","strip_prefix":""}`)
	call(422, "PATCH", "routes/1", `{"version":1,"max_retries":9}`)
	call(422, "PATCH", "backends/1", `{"version":1,"url":"http://external.example:8081"}`)
	call(200, "PATCH", "backends/1", `{"version":1,"weight":9}`)
	call(200, "PATCH", "routes/1", `{"version":1,"failure_threshold":8}`)
	snapshot, err := (config.Repository{Pool: db}).Load(ctx)
	if err != nil || float64(snapshot.Revision) != call(200, "GET", "overview", "")["saved"] || snapshot.Routes[0].Policy.FailureThreshold != 8 || snapshot.Routes[0].Backends[0].Weight != 9 {
		t.Fatal("gateway snapshot does not match committed policy and revision", err)
	}
	route := call(201, "POST", "routes", `{"name":"demo","method":"GET","path_pattern":"/demo/{id}","strip_prefix":"","permission_id":1,"algorithm":"direct"}`)
	rid := fmt.Sprint(route["id"])
	backend := call(201, "POST", "backends", `{"route_id":`+rid+`,"url":"http://localhost:8081","weight":1}`)
	call(409, "DELETE", "routes/"+rid, `{"version":1}`)
	call(422, "POST", "backends", `{"route_id":`+rid+`,"url":"http://localhost:8082","weight":1}`)
	call(200, "DELETE", "backends/"+fmt.Sprint(backend["id"]), `{"version":1}`)
	call(200, "DELETE", "routes/"+rid, `{"version":1}`)
	call(422, "POST", "routes", `{"name":"duplicate","method":"GET","path_pattern":"/api/users/{other}","strip_prefix":"/api","permission_id":1,"algorithm":"direct"}`)
	exec("ALTER TABLE audit_logs ADD CHECK(action <> 'update') NOT VALID")
	call(422, "PATCH", "clients/"+client, `{"version":4,"active":false}`)
	if call(200, "GET", "clients/"+client, "")["active"] != true {
		t.Fatal("mutation survived audit failure")
	}
	call(200, "POST", "auth/logout", "{}")
	call(401, "GET", "auth/me", "")
	signIn()
	exec("UPDATE admin_sessions SET expires_at=now()")
	call(401, "GET", "auth/me", "")
	signIn()
	call(200, "POST", "auth/change-password", fmt.Sprintf(`{"current":%q,"password":%q}`, password, rand.Text()))
	call(401, "GET", "auth/me", "")
}
func TestNoCSRF(t *testing.T) {
	r := httptest.NewRequest("POST", "/admin/v1/auth/login", nil)
	w := httptest.NewRecorder()
	admin.New(nil).ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
