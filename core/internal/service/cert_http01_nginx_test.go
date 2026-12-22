package service

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ypanel/core/internal/model"
)

// Optional real nginx regression. All listeners, configuration and files stay in the
// test environment; the test never uses the installed nginx service or TCP 80.
func TestHTTP01NginxServesChallengeWithoutChangingOtherPaths(t *testing.T) {
	nginx := os.Getenv("YPANEL_TEST_NGINX")
	if nginx == "" {
		nginx, _ = exec.LookPath("nginx")
	}
	if nginx == "" {
		t.Skip("nginx not installed; set YPANEL_TEST_NGINX to run integration test")
	}
	bind, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := bind.Addr().String()
	if err := bind.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "www")
	challenge := filepath.Join(root, ".well-known", "acme-challenge")
	if err := os.MkdirAll(challenge, 0o755); err != nil {
		t.Fatal(err)
	}
	const token = "test_challenge-token"
	const value = "synthetic-validation-content"
	if err := os.WriteFile(filepath.Join(challenge, token), []byte(value), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(challenge, token), filepath.Join(challenge, "link_token")); err != nil {
		t.Fatal(err)
	}
	staticRoot := filepath.Join(dir, "sites", "static-site")
	if err := os.MkdirAll(staticRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticRoot, "example.txt"), []byte("ordinary static content"), 0o644); err != nil {
		t.Fatal(err)
	}
	var conf strings.Builder
	conf.WriteString("worker_processes 1; pid " + filepath.Join(dir, "nginx.pid") + "; error_log stderr;\n events {}\n http { access_log off;\n")
	fmt.Fprintf(&conf, "    root %s;\n", filepath.Join(dir, "empty"))
	// Distribution builds may default these to absolute paths under /var/lib/nginx.
	for _, module := range []string{"client_body", "proxy", "fastcgi", "uwsgi", "scgi"} {
		fmt.Fprintf(&conf, "    %s_temp_path %s;\n", module, filepath.Join(dir, module))
	}
	part := func(raw string) string {
		return strings.NewReplacer("listen 80;", "listen "+address+";", "listen 80 ssl;", "listen "+address+" ssl;",
			"/var/www/.ypanel-acme", root, "/var/www/sites/", filepath.Join(dir, "sites")+"/").Replace(raw)
	}
	for i, mode := range []string{"redirect", "deny", "both"} {
		site := &model.Site{ID: uint(i + 1), Name: mode + "-site", Domain: mode + ".example.test", Port: 80, Type: "static", CertDomain: mode + ".example.test", HTTPSJSON: `{"httpMode":"` + mode + `"}`}
		generated := renderSiteConf(site, true, true)
		// Only port-80 server blocks are needed for this test.
		blocks := strings.Split(generated, fmt.Sprintf("# ypanel-site:%d\nserver {\n", site.ID))
		if len(blocks) != 3 {
			t.Fatalf("unexpected generated configuration: %s", generated)
		}
		conf.WriteString(part("server {\n" + blocks[1]))
	}
	// The static/normal and reverse-proxy template paths must both place the challenge before
	// application routing. An explicit redirect in the proxy substitutes for a real upstream.
	for i, kind := range []string{"static", "proxy"} {
		site := &model.Site{ID: uint(10 + i), Name: kind + "-site", Domain: kind + ".example.test", Port: 80, Type: kind}
		if kind == "proxy" {
			site.ConfJSON = `{"redirect":{"enable":true,"target":"https://new.example.test","code":302}}`
		}
		conf.WriteString(part(renderSiteConf(site, false, true)))
	}
	conf.WriteString("\n}\n")
	confPath := filepath.Join(dir, "nginx.conf")
	if err := os.WriteFile(confPath, []byte(conf.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-p", dir, "-c", confPath, "-e", "stderr", "-g", "daemon off; master_process off;"}
	if out, err := exec.CommandContext(t.Context(), nginx, append(args, "-t")...).CombinedOutput(); err != nil {
		t.Fatalf("nginx -t: %v\n%s\n%s", err, out, conf.String())
	}
	nginxLog := filepath.Join(dir, "run.log")
	logs, err := os.Create(nginxLog)
	if err != nil {
		t.Fatal(err)
	}
	process := exec.CommandContext(t.Context(), nginx, args...)
	process.Stdout, process.Stderr = logs, logs
	if err := process.Start(); err != nil {
		_ = logs.Close()
		t.Fatal(err)
	}
	defer func() {
		_ = process.Process.Kill()
		_ = process.Wait()
		_ = logs.Close()
	}()
	for i := 0; i < 100; i++ {
		conn, err := net.DialTimeout("tcp4", address, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if i == 99 {
			log, _ := os.ReadFile(nginxLog)
			t.Fatalf("nginx not listening: %v\n%s", err, log)
		}
		time.Sleep(10 * time.Millisecond)
	}
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request := func(host, method, path string) (int, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, "http://"+address+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host + ".example.test"
		resp, err := client.Do(r)
		if err != nil {
			return 0, err.Error() // nginx 444 intentionally closes without an HTTP response
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(b)
	}
	for _, host := range []string{"redirect", "deny", "both", "static", "proxy"} {
		if code, body := request(host, http.MethodGet, http01URLPrefix+token); code != 200 || body != value {
			t.Errorf("%s: challenge GET returned %d: %s", host, code, body)
		}
	}
	if code, body := request("static", http.MethodGet, "/example.txt"); code != 200 || body != "ordinary static content" {
		t.Errorf("ordinary static file returned %d: %s", code, body)
	}
	for _, want := range []struct {
		host, method, path string
		status             int
	}{
		{"redirect", http.MethodGet, "/other", 301},
		{"deny", http.MethodGet, "/other", 0},
		{"both", http.MethodGet, "/other", 404},
		{"proxy", http.MethodGet, "/other", 302},
		{"static", http.MethodGet, http01URLPrefix + "unknown", 404},
		{"static", http.MethodGet, http01URLPrefix + "link_token", 404},
		{"static", http.MethodPost, http01URLPrefix + token, 403},
		{"static", http.MethodGet, http01URLPrefix, 404},
	} {
		if code, body := request(want.host, want.method, want.path); code != want.status {
			t.Errorf("%s %s %s returned %s, want %s: %s", want.host, want.method, want.path, strconv.Itoa(code), strconv.Itoa(want.status), body)
		}
	}
}
