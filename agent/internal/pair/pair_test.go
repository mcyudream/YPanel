package pair

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPairValidatesResponse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"http error with JSON", 403, `{}`, "HTTP 403"},
		{"missing endpoint", 404, `404 page not found`, "HTTP 404"},
		{"gateway error", 502, `<html>bad gateway</html>`, "HTTP 502"},
		{"HTML success", 200, `<html>login</html>`, "JSON"},
		{"missing token", 200, `{"code":0,"data":{}}`, "token"},
		{"expired code", 200, `{"code":1001,"message":"配对码无效、已使用或已过期"}`, "已过期"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := Pair(context.Background(), srv.URL, "TESTCODE", "node-test", "127.0.0.1:9527", "test")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q error, got %v", tc.want, err)
			}
		})
	}
}

func TestPairValidatesInputBeforeRequest(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"code":0,"data":{"token":"test-token"}}`))
	}))
	defer srv.Close()
	for _, tc := range []struct{ core, code, name, addr string }{
		{srv.URL, "", "node-test", "127.0.0.1:9527"},
		{srv.URL, "TESTCODE", "Invalid_Name", "127.0.0.1:9527"},
		{srv.URL, "TESTCODE", "12", "127.0.0.1:9527"},
		{srv.URL, "TESTCODE", "node-test", "invalid"},
		{srv.URL, "TESTCODE", "node-test", "127.0.0.1:0"},
		{srv.URL, "TESTCODE", "node-test", "127.0.0.1:65536"},
		{srv.URL + "?code=secret", "TESTCODE", "node-test", "127.0.0.1:9527"},
	} {
		if _, err := Pair(context.Background(), tc.core, tc.code, tc.name, tc.addr, "test"); err == nil {
			t.Errorf("invalid pairing input accepted: name=%q addr=%q", tc.name, tc.addr)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid inputs consumed %d requests", calls)
	}
}

func TestPairDoesNotFollowRedirect(t *testing.T) {
	calls := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"code":0,"data":{"token":"test-token"}}`))
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := Pair(context.Background(), srv.URL, "TESTCODE", "node-test", "127.0.0.1:9527", "test")
	if err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 0 {
		t.Fatal("pairing request followed redirect")
	}
}

func TestPairAdvertisesExplicitIPv6Listener(t *testing.T) {
	var req PairRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/pair" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"token":"test-token"}}`))
	}))
	defer srv.Close()
	cred, err := Pair(context.Background(), srv.URL+"/", "testcode", "node-test", "[::1]:19527", "test")
	if err != nil {
		t.Fatal(err)
	}
	if req.Addr != "http://[::1]:19527" || req.Code != "TESTCODE" {
		t.Fatalf("unexpected advertised address/code: %s %s", req.Addr, req.Code)
	}
	if cred.CoreURL != srv.URL || cred.Token != "test-token" {
		t.Fatal("incorrect saved core or token")
	}
}

func TestSaveCredentialsAtomicAndPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials", "agent.json")
	old := &Credentials{CoreURL: "http://old-core", Name: "node-old", Token: "old-test-token"}
	if err := Save(path, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	next := &Credentials{CoreURL: "http://new-core", Name: "node-new", Token: "new-test-token"}
	if err := Save(path, next); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials permissions = %o", info.Mode().Perm())
	}
	if err := Save(path, &Credentials{}); err == nil {
		t.Fatal("invalid credentials were saved")
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if *got != *next {
		t.Fatal("failed save changed existing credentials")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatal("temporary credential files left behind")
	}
}

func TestPairAndSavePreservesCredentialsOnFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.json")
	old := &Credentials{CoreURL: "http://old-core", Name: "node-old", Token: "old-test-token"}
	if err := Save(path, old); err != nil {
		t.Fatal(err)
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"code":1001,"message":"配对码已过期"}`))
	}))
	defer srv.Close()
	if _, err := PairAndSave(context.Background(), path, srv.URL, "TESTCODE", "node-test", "127.0.0.1:9527", "test"); err == nil {
		t.Fatal("failed pairing reported success")
	}
	got, err := Load(path)
	if err != nil || *got != *old {
		t.Fatal("existing credentials changed")
	}
	if calls != 1 {
		t.Fatalf("pair retried %d times", calls)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("pairing left temporary credentials")
	}
}

func TestPairAndSavePreflightsCredentialPath(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "agent.json")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer srv.Close()
	_, err := PairAndSave(context.Background(), blocked, srv.URL, "TESTCODE", "node-test", "127.0.0.1:9527", "test")
	if err == nil || calls != 0 {
		t.Fatalf("unwritable credential path consumed a code: calls=%d err=%v", calls, err)
	}
}

func TestPairCancellation(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := Pair(ctx, srv.URL, "TESTCODE", "node-test", "127.0.0.1:9527", "test"); err == nil {
		t.Fatal("cancelled pairing succeeded")
	}
	if time.Since(started) > time.Second {
		t.Fatal("pair ignored context deadline")
	}
}

func TestPairRoutesWildcardListenerToCore(t *testing.T) {
	var req PairRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&req)
		_, _ = w.Write([]byte(`{"code":0,"data":{"token":"test-token"}}`))
	}))
	defer srv.Close()
	core := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	if _, err := Pair(context.Background(), core, "TESTCODE", "node-test", "0.0.0.0:19527", "test"); err != nil {
		t.Fatal(err)
	}
	if req.Addr != "http://127.0.0.1:19527" {
		t.Fatalf("address does not follow route to core: %s", req.Addr)
	}
}

func TestDefaultNameIsValid(t *testing.T) {
	for _, host := range []string{"", "A", "123456", "My.Host_Name", "---", "主机", strings.Repeat("long-", 12)} {
		if name := DefaultName(host); !nodeNamePattern.MatchString(name) {
			t.Errorf("DefaultName(%q) = %q", host, name)
		}
	}
}
