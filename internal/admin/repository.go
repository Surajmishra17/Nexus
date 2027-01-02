package admin

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"nexus/internal/auth"
	"nexus/internal/config"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only these projections reach the API and audit snapshots.
const grants = `ARRAY(SELECT permission_id FROM plan_permissions WHERE plan_id=t.id ORDER BY permission_id) permissions`
const policy = "max_retries,retry_base_delay_ms,retry_max_delay_ms,attempt_timeout_ms,total_timeout_ms,failure_threshold,success_threshold,open_timeout_ms,max_concurrent_requests"

type resource struct{ table, fields, projection string }

var resources = map[string]resource{
	"clients":     {"clients", "name,plan_id,active", `id,name,plan_id,active,version,created_at,(SELECT name FROM plans WHERE id=t.plan_id) plan,(SELECT count(*) FROM api_keys WHERE client_id=t.id) keys,ARRAY(SELECT m.name FROM permissions m JOIN plan_permissions g ON m.id=g.permission_id WHERE g.plan_id=t.plan_id) permissions`},
	"plans":       {"plans", "name,capacity,refill_rate", `id,name,capacity,refill_rate,version,(SELECT count(*) FROM clients WHERE plan_id=t.id) clients,` + grants},
	"permissions": {"permissions", "name", "id,name"},
	"routes":      {"routes", "name,method,path_pattern,strip_prefix,permission_id,algorithm,active", `id,name,method,path_pattern,strip_prefix,permission_id,algorithm,active,version,(SELECT name FROM permissions WHERE id=t.permission_id) permission,(SELECT count(*) FROM backends WHERE route_id=t.id) backends,` + policy},
	"backends":    {"backends", "route_id,url,weight,active", `id,route_id,url,weight,active,version,(SELECT name FROM routes WHERE id=t.route_id) route,(SELECT algorithm FROM routes WHERE id=t.route_id) algorithm,(SELECT sum(weight) FROM backends WHERE active AND route_id=t.route_id) total_weight`},
	"api-keys":    {"api_keys", "name,client_id,expires_at", `id,name,client_id,expires_at,revoked_at,created_at,version,'key-'||id identifier,active AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now()) active`},
	"audit-logs":  {"audit_logs", "", `id,administrator_id,action,resource_type,resource_id,request_id,created_at,sanitized_old_value,sanitized_new_value`},
}

func (r resource) base() string { return "(SELECT " + r.projection + " FROM " + r.table + " t) item" }
func (q *request) one(id string) (object, error) {
	var v object
	e := q.QueryRow(q, "SELECT to_jsonb(item) FROM "+resources[q.kind].base()+" WHERE id::text=$1", id).Scan(&v)
	return v, e
}
func (q *request) read(p url.Values) (any, error) {
	r, ok := resources[q.kind]
	if !ok || q.op != "" {
		return nil, missing
	}
	if q.id != "" {
		return q.one(q.id)
	}
	page, size := 1, 20
	if p.Has("page") {
		page, _ = strconv.Atoi(p.Get("page"))
	}
	if p.Has("size") {
		size, _ = strconv.Atoi(p.Get("size"))
	}
	if page < 1 || page > 100000 || size < 1 || size > 100 || len(p.Get("q")) > 128 {
		return nil, invalid
	}
	sort := "id DESC"
	if p.Get("sort") == "name" && strings.Contains(r.fields, "name") {
		sort = "name,id"
	} else if p.Get("sort") == "id" {
		sort = "id"
	} else if p.Get("sort") != "" {
		return nil, invalid
	}
	args := []any{p.Get("q")}
	where := ` WHERE concat_ws(' ',id,to_jsonb(item)->>'name',to_jsonb(item)->>'identifier',to_jsonb(item)->>'url',to_jsonb(item)->>'path_pattern',to_jsonb(item)->>'resource_id',to_jsonb(item)->>'action',to_jsonb(item)->>'request_id') ILIKE '%'||$1::text||'%'`
	for _, k := range strings.Fields("active plan_id route_id client_id method resource_type resource_id administrator_id action") {
		if v := p.Get(k); v != "" {
			args = append(args, v)
			where += fmt.Sprintf(" AND to_jsonb(item)->>'%s'=$%d", k, len(args))
		}
	}
	for _, k := range []string{"from", "to"} {
		if v := p.Get(k); v != "" {
			d, e := time.Parse("2006-01-02", v)
			if e != nil || q.kind != "audit-logs" {
				return nil, invalid
			}
			op := ">="
			if k == "to" {
				op = "<"
				d = d.AddDate(0, 0, 1)
			}
			args = append(args, d)
			where += fmt.Sprintf(" AND created_at %s $%d", op, len(args))
		}
	}
	sql := fmt.Sprintf(`WITH filtered AS (SELECT * FROM %s%s) SELECT jsonb_build_object('total',(SELECT count(*) FROM filtered),'items',COALESCE((SELECT jsonb_agg(a) FROM (SELECT * FROM filtered ORDER BY %s LIMIT %d OFFSET %d) a),'[]'))`, r.base(), where, sort, size, (page-1)*size)
	var result object
	e := q.QueryRow(q, sql, args...).Scan(&result)
	return result, e
}
func (q *request) mutate() (any, error) {
	r, ok := resources[q.kind]
	if !ok || r.fields == "" {
		return nil, missing
	}
	if _, e := q.Exec(q, "SELECT pg_advisory_xact_lock(90819091)"); e != nil {
		return nil, e
	}
	var before object
	var e error
	if q.id != "" {
		before, e = q.one(q.id)
		if e != nil {
			return nil, e
		}
		version, valid := q.body["version"].(json.Number)
		if !valid || fmt.Sprint(before["version"]) != version.String() || before["version"] == nil {
			return nil, conflict
		}
		delete(q.body, "version")
	}
	if q.kind == "api-keys" {
		return q.keys(before)
	}
	action := "update"
	id := q.id
	switch {
	case q.method == "DELETE" && id != "" && q.op == "" && len(q.body) == 0 && slices.Contains([]string{"routes", "plans", "backends"}, q.kind):
		if q.kind == "plans" {
			if _, e = q.Exec(q, "DELETE FROM plan_permissions WHERE plan_id::text=$1", id); e != nil {
				return nil, e
			}
		}
		e = q.QueryRow(q, "DELETE FROM "+r.table+" WHERE id::text=$1 AND version=$2 RETURNING id::text", id, int64(before["version"].(float64))).Scan(&id)
		if e != nil {
			return nil, e
		}
		return nil, q.audit("delete", id, before, nil)
	case q.method == "POST" && id == "" && q.op == "":
		action = "create"
	case q.method == "PATCH" && id != "" && q.op == "":
	default:
		return nil, missing
	}
	perms, set := q.body["permissions"]
	if q.kind == "plans" {
		delete(q.body, "permissions")
	}
	fields := r.fields
	if q.kind == "routes" && id != "" {
		fields += "," + policy
	}
	cols, vals := []string{}, []string{}
	for k, v := range q.body {
		if !slices.Contains(strings.Split(fields, ","), k) {
			return nil, invalid
		}
		if e = validate(k, v); e != nil {
			return nil, e
		}
		cols = append(cols, k)
		vals = append(vals, "x."+k)
	}
	if q.kind == "plans" && q.str("name") != "" {
		var dup bool
		if e = q.QueryRow(q, "SELECT EXISTS(SELECT FROM plans WHERE lower(trim(name))=lower($1) AND id::text<>$2)", q.str("name"), id).Scan(&dup); e != nil {
			return nil, e
		}
		if dup {
			return nil, problem{409, "duplicate", "Plan already exists"}
		}
	}
	if id == "" && q.kind == "clients" {
		cols = append(cols, "id")
		vals = append(vals, "x.id")
		q.body["id"] = "cl_" + rand.Text()
	}
	source := "jsonb_populate_record(NULL::" + r.table + ",$1::jsonb) x"
	args := []any{q.body}
	sql := ""
	if id == "" {
		sql = "INSERT INTO " + r.table + "(" + strings.Join(cols, ",") + ") SELECT " + strings.Join(vals, ",") + " FROM " + source + " RETURNING id::text"
	} else {
		assign := "version=t.version+1"
		for i, k := range cols {
			assign += "," + k + "=" + vals[i]
		}
		sql = "UPDATE " + r.table + " t SET " + assign + " FROM " + source + " WHERE t.id::text=$2 AND t.version=$3 RETURNING t.id::text"
		args = append(args, id, int64(before["version"].(float64)))
	}
	if (len(cols) == 0 && !(set && id != "")) || (id == "" && q.kind == "clients" && len(cols) == 1) {
		return nil, invalid
	}
	if e = q.QueryRow(q, sql, args...).Scan(&id); e != nil {
		return nil, e
	}
	if set {
		list, ok := perms.([]any)
		if !ok || len(list) > 1000 {
			return nil, invalid
		}
		if _, e = q.Exec(q, "DELETE FROM plan_permissions WHERE plan_id::text=$1", id); e != nil {
			return nil, e
		}
		for _, p := range list {
			if validate("permission_id", p) != nil {
				return nil, invalid
			}
			if _, e = q.Exec(q, "INSERT INTO plan_permissions VALUES($1::text::bigint,$2::text::bigint)", id, fmt.Sprint(p)); e != nil {
				return nil, e
			}
		}
	}
	if q.kind == "routes" || q.kind == "backends" || q.kind == "plans" {
		var s config.Snapshot
		if e = config.ReadSnapshot(q, q.Tx, &s, true); e != nil {
			return nil, e
		}
		if e = config.Validate(s); e != nil {
			return nil, problem{422, "configuration", e.Error()}
		}
	}
	after, e := q.one(id)
	if e != nil {
		return nil, e
	}
	return after, q.audit(action, id, before, after)
}
func validate(k string, v any) error {
	bad := problem{422, k, "Invalid " + strings.ReplaceAll(k, "_", " ")}
	switch k {
	case "name", "url", "method", "strip_prefix", "path_pattern", "algorithm", "client_id":
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) != s || len(s) > 256 || s == "" && k != "strip_prefix" {
			return bad
		}
		if k == "url" {
			u, e := url.Parse(s)
			if e != nil || !slices.Contains(strings.Split(env("ADMIN_UPSTREAM_PORTS", "8081,8082,8083,8084"), ","), u.Port()) {
				return problem{422, k, "Choose an approved service port"}
			}
		}
	case "active":
		if _, ok := v.(bool); !ok {
			return bad
		}
	default:
		n, ok := v.(json.Number)
		if !ok {
			return bad
		}
		if k != "refill_rate" {
			if _, e := n.Int64(); e != nil {
				return bad
			}
		}
	}
	return nil
}
func (q *request) keys(before object) (any, error) {
	action := "create"
	if before != nil {
		if q.method != "POST" || len(q.body) != 0 || !slices.Contains([]string{"rotate", "revoke"}, q.op) {
			return nil, invalid
		}
		action = q.op
		tag, e := q.Exec(q, `UPDATE api_keys SET active=false,revoked_at=now(),version=version+1 WHERE id::text=$1 AND version=$2 AND active AND revoked_at IS NULL`, q.id, int64(before["version"].(float64)))
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() != 1 {
			return nil, conflict
		}
		after, e := q.one(q.id)
		if e != nil {
			return nil, e
		}
		if e = q.audit("revoke", q.id, before, after); e != nil {
			return nil, e
		}
		if action == "revoke" {
			return after, nil
		}
		q.body = object{"name": before["name"], "client_id": before["client_id"], "expires_at": before["expires_at"]}
	} else if q.method != "POST" || q.op != "" {
		return nil, missing
	}
	for k := range q.body {
		if k != "expires_at" && k != "name" && k != "client_id" {
			return nil, invalid
		}
	}
	if validate("name", q.body["name"]) != nil || validate("client_id", q.body["client_id"]) != nil {
		return nil, invalid
	}
	var expires *time.Time
	if q.body["expires_at"] != nil {
		d, e := time.Parse(time.RFC3339Nano, q.str("expires_at"))
		if e != nil || !d.After(time.Now()) {
			return nil, problem{422, "expires_at", "Expiration must be in the future"}
		}
		expires = &d
	}
	raw, e := auth.GenerateAPIKey()
	if e != nil {
		return nil, e
	}
	var id string
	e = q.QueryRow(q, "INSERT INTO api_keys(name,client_id,expires_at,key_hash) VALUES($1,$2,$3,$4) RETURNING id::text", q.str("name"), q.str("client_id"), expires, auth.HashAPIKey(raw)).Scan(&id)
	if e != nil {
		return nil, e
	}
	after, e := q.one(id)
	if e != nil {
		return nil, e
	}
	return object{"key": raw, "metadata": after}, q.audit(action, id, before, after)
}
