package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jyunji-watanabe/enterprise-aidd-lab-cc/backend/internal/httpapi"
	"github.com/jyunji-watanabe/enterprise-aidd-lab-cc/backend/internal/seed"
	"github.com/jyunji-watanabe/enterprise-aidd-lab-cc/backend/internal/service"
	"github.com/jyunji-watanabe/enterprise-aidd-lab-cc/backend/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	return newServerWith(t, httpapi.Options{})
}

func newServerWith(t *testing.T, opts httpapi.Options) *httptest.Server {
	t.Helper()
	return newServerLogging(t, opts, io.Discard)
}

func newServerLogging(t *testing.T, opts httpapi.Options, logs io.Writer) *httptest.Server {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	svc := service.New(st, logger)
	svc.BcryptCost = bcrypt.MinCost
	if err := seed.Run(ctx, svc); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(httpapi.New(svc, logger, opts).Handler())
	t.Cleanup(ts.Close)
	return ts
}

type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func newClient(t *testing.T, ts *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: ts.URL, http: &http.Client{Jar: jar}}
}

func login(t *testing.T, ts *httptest.Server, user string) *client {
	c := newClient(t, ts)
	if code, body := c.call("POST", "/api/auth/login", map[string]string{"userId": user, "password": seed.DefaultPassword}); code != 200 {
		t.Fatalf("login %s: %d %s", user, code, body)
	}
	return c
}

func (c *client) call(method, path string, body any) (int, string) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (c *client) json(method, path string, body any, wantCode int, out any) {
	c.t.Helper()
	code, resp := c.call(method, path, body)
	if code != wantCode {
		c.t.Fatalf("%s %s: got %d want %d: %s", method, path, code, wantCode, resp)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(resp), out); err != nil {
			c.t.Fatalf("decode %s: %v", resp, err)
		}
	}
}

func TestRequestLog(t *testing.T) {
	var logs bytes.Buffer
	ts := newServerLogging(t, httpapi.Options{BatchToken: "s3cret-token"}, &logs)
	c := login(t, ts, "employee1")
	c.json("GET", "/api/expenses?q=in-query", nil, 200, nil)
	newClient(t, ts).call("POST", "/api/auth/login", map[string]string{"userId": "typed-as-id", "password": "wrong-pass"})
	req, _ := http.NewRequest("POST", ts.URL+"/api/admin/batch/reminders", nil)
	req.Header.Set("Authorization", "Bearer s3cret-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	c.call("GET", "/api/health", nil)
	u, _ := url.Parse(ts.URL)
	session := c.http.Jar.Cookies(u)[0].Value
	ts.Close() // waits for the handlers, so every record is written

	type record struct {
		Msg        string   `json:"msg"`
		Method     string   `json:"method"`
		Path       string   `json:"path"`
		Status     int      `json:"status"`
		DurationMS *float64 `json:"duration_ms"`
		UserID     string   `json:"user_id"`
	}
	var got []string
	out := logs.String()
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var r record
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("not JSON: %s", line)
		}
		if r.Msg != "request" {
			continue
		}
		if r.DurationMS == nil {
			t.Errorf("no numeric duration_ms: %s", line)
		}
		got = append(got, strings.TrimSpace(r.Method+" "+r.Path+" "+strconv.Itoa(r.Status)+" "+r.UserID))
	}
	want := []string{
		"POST /api/auth/login 200 employee1",
		"GET /api/expenses 200 employee1",
		"POST /api/auth/login 401",
		"POST /api/admin/batch/reminders 200 system",
	}
	if !slices.Equal(got, want) {
		t.Errorf("request records:\n got %q\nwant %q", got, want)
	}
	for _, secret := range []string{seed.DefaultPassword, "wrong-pass", "typed-as-id", "in-query", "s3cret-token", session} {
		if strings.Contains(out, secret) {
			t.Errorf("log contains %q", secret)
		}
	}
}

func TestUnauthenticatedIs401(t *testing.T) {
	ts := newServer(t)
	c := newClient(t, ts)
	for _, p := range []string{"/api/auth/me", "/api/expenses", "/api/users", "/api/admin/audit-logs"} {
		if code, _ := c.call("GET", p, nil); code != http.StatusUnauthorized {
			t.Errorf("GET %s: got %d want 401", p, code)
		}
	}
	if code, _ := c.call("POST", "/api/auth/login", map[string]string{"userId": "employee1", "password": "bad"}); code != 401 {
		t.Errorf("bad login: %d", code)
	}
}

// TestAdminEndpointsForbiddenForNonAdmins calls every admin-only endpoint
// directly as Employee and Manager and expects 403 Forbidden.
func TestAdminEndpointsForbiddenForNonAdmins(t *testing.T) {
	ts := newServer(t)
	endpoints := []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/users", nil},
		{"POST", "/api/users", map[string]any{"id": "hacker", "name": "h", "departmentId": 1, "role": "Admin", "password": "password123"}},
		{"PUT", "/api/users/employee1", map[string]any{"name": "h", "departmentId": 1, "role": "Admin"}},
		{"DELETE", "/api/users/employee2", nil},
		{"POST", "/api/accounts", map[string]any{"code": "X1", "name": "x"}},
		{"PUT", "/api/accounts/1", map[string]any{"code": "X1", "name": "x"}},
		{"DELETE", "/api/accounts/1", nil},
		{"GET", "/api/accounts?all=1", nil},
		{"POST", "/api/departments", map[string]any{"code": "X1", "name": "x"}},
		{"PUT", "/api/departments/1", map[string]any{"code": "X1", "name": "x"}},
		{"DELETE", "/api/departments/1", nil},
		{"GET", "/api/admin/audit-logs", nil},
		{"GET", "/api/admin/audit-logs/verify", nil},
		{"GET", "/api/admin/exports/settled.csv?from=2026-01-01&to=2026-12-31", nil},
		{"POST", "/api/admin/batch/reminders", nil},
		{"GET", "/api/admin/batch/reminders", nil},
		{"GET", "/api/expenses?scope=all", nil},
	}
	for _, user := range []string{"employee1", "manager1"} {
		c := login(t, ts, user)
		for _, e := range endpoints {
			if code, body := c.call(e.method, e.path, e.body); code != http.StatusForbidden {
				t.Errorf("%s %s %s: got %d want 403 (%s)", user, e.method, e.path, code, body)
			}
		}
	}
	// Sanity: the admin can use them.
	admin := login(t, ts, "admin1")
	admin.json("GET", "/api/users", nil, 200, nil)
	admin.json("GET", "/api/admin/audit-logs", nil, 200, nil)
}

func TestBatchToken(t *testing.T) {
	const batch = "/api/admin/batch/reminders"
	post := func(ts *httptest.Server, method, path, auth string) (int, string) {
		req, _ := http.NewRequest(method, ts.URL+path, nil)
		req.Header.Set("Authorization", auth)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	ts := newServerWith(t, httpapi.Options{BatchToken: "s3cret"})
	for _, tc := range []struct {
		name, method, path, auth string
		want                     int
	}{
		{"valid token", "POST", batch, "Bearer s3cret", 200},
		{"wrong token", "POST", batch, "Bearer wrong", 401},
		{"empty token", "POST", batch, "Bearer ", 401},
		{"no token", "POST", batch, "", 401},
		{"token does not list reminders", "GET", batch, "Bearer s3cret", 401},
		{"token does not open other admin APIs", "GET", "/api/users", "Bearer s3cret", 401},
	} {
		if code, body := post(ts, tc.method, tc.path, tc.auth); code != tc.want {
			t.Errorf("%s: got %d want %d (%s)", tc.name, code, tc.want, body)
		}
	}
	// Only the valid call ran the batch, and it is attributed to the system actor.
	admin := login(t, ts, "admin1")
	var logs struct {
		Items []struct {
			ActorID string `json:"actorId"`
		} `json:"items"`
	}
	admin.json("GET", "/api/admin/audit-logs?action="+service.AuditBatchReminder, nil, 200, &logs)
	if len(logs.Items) != 1 || logs.Items[0].ActorID != service.SystemActor.UserID {
		t.Errorf("batch audit entries: got %+v, want exactly one by %q", logs.Items, service.SystemActor.UserID)
	}
	// An admin session can still run the batch.
	admin.json("POST", batch, nil, 200, nil)

	// Without a configured token, no bearer value is accepted.
	off := newServer(t)
	for _, auth := range []string{"Bearer ", "Bearer s3cret"} {
		if code, _ := post(off, "POST", batch, auth); code != 401 {
			t.Errorf("token disabled, %q: got %d want 401", auth, code)
		}
	}
}

type expense struct {
	ID             int64    `json:"id"`
	Status         string   `json:"status"`
	AllowedActions []string `json:"allowedActions"`
	History        []struct {
		Comment string `json:"comment"`
	} `json:"history"`
}

func TestApprovalFlowOverHTTP(t *testing.T) {
	ts := newServer(t)
	emp, mgr, mgr2, adm := login(t, ts, "employee1"), login(t, ts, "manager1"), login(t, ts, "manager2"), login(t, ts, "admin1")

	var accs []struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	emp.json("GET", "/api/accounts", nil, 200, &accs)

	var e expense
	emp.json("POST", "/api/expenses", map[string]any{"title": "HTTP", "items": []map[string]any{
		{"useDate": "2026-10-01", "accountId": accs[0].ID, "amount": 30000, "description": "短い"},
	}}, 201, &e)
	path := "/api/expenses/" + itoa(e.ID)

	// Business rule enforced by the API: 422 with field errors.
	code, body := emp.call("POST", path+"/submit", nil)
	if code != 422 || !strings.Contains(body, "items[0].description") {
		t.Fatalf("submit short description: %d %s", code, body)
	}
	emp.json("PUT", path, map[string]any{"title": "HTTP", "items": []map[string]any{
		{"useDate": "2026-10-01", "accountId": accs[0].ID, "amount": 30000, "description": strings.Repeat("あ", 50)},
	}}, 200, nil)
	emp.json("POST", path+"/submit", nil, 200, &e)
	if e.Status != "SUBMITTED" {
		t.Fatalf("status %s", e.Status)
	}

	// Other users cannot see it; other-department manager gets 403.
	if code, _ := login(t, ts, "employee2").call("GET", path, nil); code != 403 {
		t.Fatalf("employee2 view: %d", code)
	}
	if code, _ := mgr2.call("POST", path+"/approve", map[string]string{"comment": "ok"}); code != 403 {
		t.Fatalf("manager2 approve: %d", code)
	}
	// Employee cannot settle; admin cannot settle before manager approval (409).
	if code, _ := emp.call("POST", path+"/settle", map[string]string{"comment": "x"}); code != 403 {
		t.Fatalf("employee settle: %d", code)
	}
	if code, _ := adm.call("POST", path+"/settle", map[string]string{"comment": "x"}); code != 409 {
		t.Fatalf("admin settle submitted: %d", code)
	}
	// Comment is required for approval.
	if code, _ := mgr.call("POST", path+"/approve", map[string]string{"comment": ""}); code != 422 {
		t.Fatalf("approve without comment: %d", code)
	}
	mgr.json("POST", path+"/approve", map[string]string{"comment": "承認"}, 200, &e)
	adm.json("POST", path+"/reject", map[string]string{"comment": "領収書不備"}, 200, &e)
	if e.Status != "REJECTED" || len(e.AllowedActions) != 0 {
		t.Fatalf("after reject: %+v", e)
	}
	// REJECTED -> SETTLED is refused with 409 Conflict.
	if code, _ := adm.call("POST", path+"/settle", map[string]string{"comment": "x"}); code != 409 {
		t.Fatalf("settle rejected: %d", code)
	}
	if code, _ := adm.call("POST", path+"/bogus", nil); code != 404 {
		t.Fatalf("unknown action: %d", code)
	}
	emp.json("GET", path, nil, 200, &e)
	if len(e.History) != 3 || e.History[2].Comment != "領収書不備" {
		t.Fatalf("history: %+v", e.History)
	}
}

func TestCrossOriginMutationRejected(t *testing.T) {
	ts := newServer(t)
	c := login(t, ts, "employee1")
	req, _ := http.NewRequest("POST", ts.URL+"/api/expenses", strings.NewReader(`{"title":"x","items":[]}`))
	req.Header.Set("Origin", "https://evil.example")
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("cross-origin POST: %d", resp.StatusCode)
	}
}

func TestCSVExportAndAttachmentOverHTTP(t *testing.T) {
	ts := newServer(t)
	adm := login(t, ts, "admin1")
	code, body := adm.call("GET", "/api/admin/exports/settled.csv?from=2026-01-01&to=2099-12-31", nil)
	if code != 200 || !strings.Contains(body, "精算日,申請番号") || strings.Count(body, "\n") != 4 {
		t.Fatalf("csv: %d\n%s", code, body)
	}

	emp := login(t, ts, "employee1")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "receipt.png")
	_, _ = fw.Write([]byte("fake-png"))
	_ = mw.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/api/attachments", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := emp.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var att struct {
		ID int64 `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&att)
	_ = resp.Body.Close()
	if resp.StatusCode != 201 || att.ID == 0 {
		t.Fatalf("upload: %d", resp.StatusCode)
	}
	if code, body := emp.call("GET", "/api/attachments/"+itoa(att.ID), nil); code != 200 || body != "fake-png" {
		t.Fatalf("download: %d %s", code, body)
	}
	if code, _ := login(t, ts, "employee2").call("GET", "/api/attachments/"+itoa(att.ID), nil); code != 403 {
		t.Fatalf("foreign download: %d", code)
	}
}

func itoa(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSPAHandlerServesFilesAndBlocksTraversal(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	parent := t.TempDir()
	dist := parent + "/dist"
	if err := os.MkdirAll(dist+"/assets", 0o750); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(dist+"/index.html", []byte("INDEX"), 0o600)
	_ = os.WriteFile(dist+"/assets/app.js", []byte("APP"), 0o600)
	_ = os.WriteFile(parent+"/secret.txt", []byte("SECRET"), 0o600)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := httpapi.New(service.New(st, logger), logger, httpapi.Options{StaticDir: dist}).Handler()
	get := func(path string) string {
		req := httptest.NewRequest("GET", "/", nil)
		req.URL.Path = path // bypass client-side cleaning to send raw traversal paths
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	if got := get("/assets/app.js"); got != "APP" {
		t.Errorf("static file: %q", got)
	}
	// Unknown paths (client-side routes) fall back to index.html.
	for _, p := range []string{"/", "/expenses/1", "/secret.txt"} {
		if got := get(p); got != "INDEX" {
			t.Errorf("%s: want index fallback, got %q", p, got)
		}
	}
	// Traversal attempts never expose files outside the static directory
	// (the mux redirects them to the cleaned in-root path).
	for _, p := range []string{"/../secret.txt", "/assets/../../secret.txt", "/..", "/assets/../../../etc/passwd"} {
		if got := get(p); strings.Contains(got, "SECRET") || strings.Contains(got, "root:") {
			t.Errorf("%s: leaked file outside static dir: %q", p, got)
		}
	}
}

func TestCacheControl(t *testing.T) {
	dist := t.TempDir()
	if err := os.MkdirAll(dist+"/assets", 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"index.html": "INDEX", "favicon.ico": "ICON", "assets/app-abc123.js": "APP"} {
		if err := os.WriteFile(dist+"/"+name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := httpapi.New(service.New(st, logger), logger, httpapi.Options{StaticDir: dist}).Handler()

	const immutable = "public, max-age=31536000, immutable"
	for _, tc := range []struct{ path, body, want string }{
		{"/", "INDEX", "no-cache"},
		{"/expenses/1", "INDEX", "no-cache"},
		{"/favicon.ico", "ICON", "no-cache"},
		{"/assets/app-abc123.js", "APP", immutable},
		// An asset of another version falls back to index.html, which must not be kept.
		{"/assets/app-old.js", "INDEX", "no-cache"},
		{"/assets/", "INDEX", "no-cache"},
		{"/api/health", "", "no-store"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d", tc.path, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != tc.want {
			t.Errorf("%s: Cache-Control %q, want %q", tc.path, got, tc.want)
		}
		if tc.body != "" && rec.Body.String() != tc.body {
			t.Errorf("%s: body %q, want %q", tc.path, rec.Body.String(), tc.body)
		}
	}
}
