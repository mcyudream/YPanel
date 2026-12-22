package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/dto"
)

func newHTTP01TestService(t *testing.T) *CertificateService {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cert-test.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sql.Close() })
	if err := db.AutoMigrate(&model.Site{}, &model.Setting{}, &model.Certificate{}, &model.DnsAccount{}, &model.AcmeAccount{}, &model.AppTask{}); err != nil {
		t.Fatal(err)
	}
	// Only loopback test doubles are used, even for command execution.
	nodes := &NodeService{db: db}
	s := NewCertificateService(db, nodes, NewSiteService(db, nodes), "test-key")
	s.SetTasks(NewTaskService(db))
	return s
}

func http01TestSite(t *testing.T, s *CertificateService, name, domain string) *model.Site {
	t.Helper()
	site := &model.Site{Name: name, Domain: domain, Port: 80, NodeID: "local", Type: "static", Enabled: true}
	if err := s.db.Create(site).Error; err != nil {
		t.Fatal(err)
	}
	return site
}

func TestHTTP01IssuePlanAndLegacyDNS(t *testing.T) {
	s := newHTTP01TestService(t)
	a := http01TestSite(t, s, "main-site", "example.test")
	b := http01TestSite(t, s, "san-site", "san.example.test")
	s.SetEnvGetter(func(key string) string {
		if strings.Contains(key, "ALI") {
			t.Fatalf("HTTP-01 read DNS credentials: %s", key)
		}
		return ""
	})
	acc := &model.AcmeAccount{Email: "example@example.test", CAType: "letsencrypt", KeyType: "rsa-3072"}
	if err := s.db.Create(acc).Error; err != nil {
		t.Fatal(err)
	}
	p, err := s.prepareIssue(t.Context(), CertIssueInput{
		Domain: " Example.Test. ", AltDomains: "san.example.test, example.test\nSAN.EXAMPLE.TEST", ChallengeType: challengeHTTP01,
		DeploySiteIDs: []uint{a.ID, b.ID}, AcmeAccountID: acc.ID,
	})
	if err != nil || !reflect.DeepEqual(p.alts, []string{"san.example.test"}) || p.main != "example.test" {
		t.Fatalf("HTTP-01 expected normalized deduplicated names: %+v, %v", p, err)
	}
	if cmd := p.issueCmd; !strings.Contains(cmd, " --webroot "+http01Webroot) || !strings.Contains(cmd, "--cert-home "+http01CertHome) ||
		!strings.Contains(cmd, "--keylength '3072'") || strings.Contains(cmd, "--dns") || strings.Contains(cmd, "*.") {
		t.Fatalf("HTTP-01 issue command: %s", cmd)
	}
	if cmd, _ := http01CertCommand("--renew", p.main, p.keylen); strings.Contains(cmd, " --ecc") || !strings.Contains(cmd, " --renew ") {
		t.Fatalf("RSA renewal selector: %s", cmd)
	}
	if cmd, _ := http01CertCommand("--renew", p.main, "ec-256"); !strings.HasSuffix(cmd, " --ecc") {
		t.Fatalf("ECC renewal selector: %s", cmd)
	}
	defaults, err := s.prepareIssue(t.Context(), CertIssueInput{Domain: p.main, ChallengeType: challengeHTTP01})
	if err != nil || defaults.keylen != "ec-384" || strings.Contains(defaults.issueCmd, " --force") {
		t.Fatalf("unexpected default HTTP-01 key: %+v, %v", defaults, err)
	}
	if err := s.db.Model(acc).Update("key_type", "ec-256").Error; err != nil {
		t.Fatal(err)
	}
	selected, err := s.prepareIssue(t.Context(), CertIssueInput{Domain: p.main, ChallengeType: challengeHTTP01, AcmeAccountID: acc.ID})
	if err != nil || !strings.Contains(selected.issueCmd, "--keylength 'ec-256'") || !strings.HasSuffix(selected.issueCmd, " --force") {
		t.Fatalf("explicit ec-256 compatibility missing: %+v, %v", selected, err)
	}
	for _, in := range []CertIssueInput{
		{Domain: "*.example.test", ChallengeType: challengeHTTP01},
		{Domain: "example.test", AltDomains: " *.example.test ", ChallengeType: challengeHTTP01},
		{Domain: "example.test", DnsAccountID: 100, ChallengeType: challengeHTTP01},
		{Domain: "example.test", AltDomains: "unbound.example.test", ChallengeType: challengeHTTP01},
		{Domain: "example.test", ChallengeType: "invalid"},
	} {
		if _, err := s.prepareIssue(t.Context(), in); err == nil {
			t.Errorf("unexpected successful HTTP-01 plan: %+v", in)
		}
	}
	s.SetEnvGetter(func(key string) string {
		if strings.Contains(key, "ALI") {
			return "fixture-value"
		}
		return ""
	})
	legacy, err := s.prepareIssue(t.Context(), CertIssueInput{Domain: "other.example.test"})
	if err != nil || legacy.in.ChallengeType != challengeDNS01 || !reflect.DeepEqual(legacy.alts, []string{"*.other.example.test"}) ||
		!strings.Contains(legacy.issueCmd, " --dns dns_ali ") || strings.Contains(legacy.issueCmd, "--cert-home") {
		t.Fatalf("legacy DNS plan changed: %+v, %v", legacy, err)
	}
}

func TestHTTP01EnforcesActualSiteAndNodeScope(t *testing.T) {
	s := newHTTP01TestService(t)
	site := http01TestSite(t, s, "main-site", "example.test")
	if err := s.db.Model(site).Update("owner_id", 5).Error; err != nil {
		t.Fatal(err)
	}
	in := CertIssueInput{Domain: site.Domain, ChallengeType: challengeHTTP01, DeploySiteIDs: []uint{site.ID}}
	for _, c := range []rbac.Caller{
		{UserID: 5, AllNodes: true, PermSet: map[string]struct{}{"cert:write": {}}},
		{UserID: 5, AllNodes: false, NodeSet: map[string]struct{}{"2": {}}, PermSet: map[string]struct{}{"*": {}}},
		{UserID: 6, AllNodes: true, PermSet: map[string]struct{}{"*": {}}, DataScope: "assigned"},
	} {
		if _, err := s.prepareIssue(rbac.WithCaller(t.Context(), c), in); err == nil {
			t.Errorf("forbidden caller passed: %+v", c)
		}
	}
	ok := rbac.Caller{UserID: 5, AllNodes: false, NodeSet: map[string]struct{}{"local": {}}, PermSet: map[string]struct{}{"site:write": {}, "cert:write": {}}, DataScope: "assigned"}
	if _, err := s.prepareIssue(rbac.WithCaller(t.Context(), ok), in); err != nil {
		t.Fatal(err)
	}
	remote := http01TestSite(t, s, "remote-site", "remote.example.test")
	if err := s.db.Model(remote).Update("node_id", "2").Error; err != nil {
		t.Fatal(err)
	}
	for _, input := range []CertIssueInput{
		{Domain: remote.Domain, ChallengeType: challengeHTTP01},
		{Domain: site.Domain, ChallengeType: challengeHTTP01, DeploySiteIDs: []uint{remote.ID}},
	} {
		if _, err := s.prepareIssue(t.Context(), input); err == nil {
			t.Errorf("remote site accepted: %+v", input)
		}
	}
}

type http01AgentFixture struct {
	mu                  sync.Mutex
	conf, originalConf  string
	probe               string
	route, refuseReload bool
	issueFails, skipped bool
	output              []string
}

func (f *http01AgentFixture) addTo(t *testing.T, s *CertificateService) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/agent/v1/files/read":
			_ = json.NewEncoder(w).Encode(dto.Resp[dto.FileReadResp]{Data: dto.FileReadResp{Content: f.conf}})
		case "/agent/v1/files/write":
			var payload dto.FileWriteReq
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if strings.HasSuffix(payload.Path, ".conf") {
				f.conf = payload.Content
			} else {
				f.probe = payload.Content
			}
			_ = json.NewEncoder(w).Encode(dto.Resp[struct{}]{})
		case "/agent/v1/files/delete":
			f.probe = ""
			_ = json.NewEncoder(w).Encode(dto.Resp[struct{}]{})
		case "/agent/v1/exec":
			var payload dto.ExecReq
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			f.output = append(f.output, payload.Command)
			var out dto.ExecResp
			switch cmd := payload.Command; {
			case strings.HasPrefix(cmd, "test -x"):
				out.Output = "ok"
			case strings.HasPrefix(cmd, "curl "):
				if f.route {
					out.Output = f.probe
				} else {
					out.ExitCode = 22
				}
			case strings.HasSuffix(cmd, "nginx -t"):
				if f.refuseReload && f.conf != f.originalConf {
					out.ExitCode, out.Output = 1, "nginx syntax mock failure"
				}
			case strings.HasSuffix(cmd, "nginx -s reload") || cmd == "systemctl reload nginx":
				f.route = strings.Contains(f.conf, http01Location) || strings.Contains(f.conf, hostPathMap.Replace(http01Location))
			case strings.Contains(cmd, " --issue "):
				if f.issueFails {
					out.ExitCode, out.Output = 1, "[Error] synthetic CA validation failure"
				}
			case strings.Contains(cmd, " --renew "):
				out.Output = "renewed"
				if f.skipped {
					out.ExitCode, out.Output = 2, "Skipping. Next renewal time is: tomorrow"
				}
			case strings.HasPrefix(cmd, "openssl x509"):
				out.Output = "notAfter=" + time.Now().Add(60*24*time.Hour).UTC().Format("Jan _2 15:04:05 2006 MST") + "\nissuer=O=Test CA"
			}
			_ = json.NewEncoder(w).Encode(dto.Resp[dto.ExecResp]{Data: out})
		default:
			http.NotFound(w, r) // exec/stream degrades to this fixture's aggregated response
		}
	}))
	s.nodes.local = &Node{ID: "local", BaseURL: server.URL}
	t.Cleanup(server.Close)
}

func waitHTTP01Task(t *testing.T, s *CertificateService, id uint) *model.AppTask {
	t.Helper()
	for deadline := time.Now().Add(7 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		row, err := s.tasks.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if row.Status != TaskRunning {
			return row
		}
	}
	t.Fatalf("task %d did not finish", id)
	return nil
}

func TestHTTP01IssueRetryRenewAndAutomaticSwitch(t *testing.T) {
	s := newHTTP01TestService(t)
	site := http01TestSite(t, s, "main-site", "example.test")
	original := renderSiteConf(site, false, false)
	f := &http01AgentFixture{conf: original, originalConf: original, issueFails: true}
	f.addTo(t, s)
	in := CertIssueInput{Domain: site.Domain, ChallengeType: challengeHTTP01, DeploySiteIDs: []uint{site.ID}}
	issue := func() *model.AppTask {
		t.Helper()
		out, err := s.IssueTask(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		return waitHTTP01Task(t, s, out["taskId"].(uint))
	}
	if task := issue(); task.Status != TaskFailed || !strings.Contains(task.Error, "synthetic CA validation failure") {
		t.Fatalf("failed validation should close task and allow retry: %+v", task)
	}
	f.mu.Lock()
	f.issueFails = false
	f.mu.Unlock()
	if task := issue(); task.Status != TaskSuccess {
		t.Fatalf("retry did not issue and deploy HTTP-01: %+v", task)
	}
	cert, err := s.byName(site.Domain)
	if err != nil || cert.ChallengeType != challengeHTTP01 || cert.AutoRenew || cert.NotAfter == nil {
		t.Fatalf("HTTP-01 metadata/disabled auto renewal: %+v, %v", cert, err)
	}
	bound, err := s.sites.siteByID(site.ID)
	if err != nil || bound.CertID != cert.ID {
		t.Fatalf("certificate was not bound: %+v, %v", bound, err)
	}
	if out, err := s.RenewTask(t.Context(), cert.ID); err != nil || waitHTTP01Task(t, s, out["taskId"].(uint)).Status != TaskSuccess {
		t.Fatalf("manual renewal must work even with auto-renew disabled: %+v, %v", out, err)
	}
	if err := s.db.Model(cert).Update("not_after", time.Now().Add(time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	s.scheduleHTTP01Renewals(t.Context())
	var n int64
	if err := s.db.Model(&model.AppTask{}).Where("type = ?", TaskCertRenew).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("disabled auto-renew must not start an additional task: %d, %v", n, err)
	}
	enabled := true
	if err := s.Update(t.Context(), cert.ID, CertUpdateInput{AutoRenew: &enabled}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.skipped = true // The client already has a renewed copy after a deployment failure.
	f.mu.Unlock()
	s.scheduleHTTP01Renewals(t.Context())
	var last model.AppTask
	if err := s.db.Where("type = ?", TaskCertRenew).Order("id desc").First(&last).Error; err != nil || waitHTTP01Task(t, s, last.ID).Status != TaskSuccess {
		t.Fatalf("automatic HTTP-01 renewal did not finish: %+v, %v", last, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	commands := strings.Join(f.output, "\n")
	if strings.Count(commands, " --renew ") != 2 || strings.Count(commands, " --force") != 1 || strings.Contains(commands, " --remove ") || !strings.Contains(commands, " --cert-home "+http01CertHome) || f.probe != "" {
		t.Fatalf("HTTP-01 renewal mode drift or probe file leak: %s", commands)
	}
	if strings.Count(commands, " --install-cert ") != 3 || strings.Count(commands, "work=$(mktemp") != 3 {
		t.Fatal("a skipped ACME order must still retry the local certificate deployment")
	}
}

func TestHTTP01ProtectsCustomConfigAndRollsBackFailedUpgrade(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(fmt.Sprint("custom=", custom), func(t *testing.T) {
			s := newHTTP01TestService(t)
			site := http01TestSite(t, s, "main-site", "site.example.test")
			original := renderSiteConf(site, false, false)
			if custom {
				original += "# customized\n"
			}
			f := &http01AgentFixture{conf: original, originalConf: original, refuseReload: !custom}
			f.addTo(t, s)
			if _, err := s.Issue(t.Context(), CertIssueInput{Domain: site.Domain, ChallengeType: challengeHTTP01}); err == nil {
				t.Fatal("route check unexpectedly succeeded")
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.conf != original || f.probe != "" || strings.Contains(strings.Join(f.output, "\n"), " --issue ") {
				t.Fatal("HTTP-01 rewrote custom config, left residue or called the CA without a working route")
			}
		})
	}
}

func TestHTTP01KeepsExistingCustomChallengeLocationOnRender(t *testing.T) {
	site := &model.Site{ID: 1, Name: "custom", Domain: "site.example.test", Port: 80, Type: "static",
		CustomLocations: `[{"content":"    location ^~ /.well-known/acme-challenge/ { root /var/www/custom; }"}]`}
	conf := renderSiteConf(site, false, true)
	if conf != renderSiteConf(site, false, false) || strings.Count(conf, "location ^~ "+http01URLPrefix) != 1 {
		t.Fatalf("built-in challenge location must not duplicate or shadow a custom route:\n%s", conf)
	}
}

func TestHTTP01DoesNotReplaceCertificateCreatedDuringIssue(t *testing.T) {
	s := newHTTP01TestService(t)
	site := http01TestSite(t, s, "main-site", "site.example.test")
	f := &http01AgentFixture{route: true}
	f.addTo(t, s)
	p, err := s.prepareIssue(t.Context(), CertIssueInput{Domain: site.Domain, ChallengeType: challengeHTTP01})
	if err != nil {
		t.Fatal(err)
	}
	row := &model.Certificate{CertName: p.certName, Domain: p.main, Provider: "upload"}
	if err := s.db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.issueExecute(t.Context(), nil, p); err == nil {
		t.Fatal("stale issuance must not claim a certificate name that is now in use")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Contains(strings.Join(f.output, "\n"), " --install-cert ") {
		t.Fatal("stale issuance attempted to replace the existing certificate files")
	}
}

func TestHTTP01PublishPreservesLivePairAfterFailure(t *testing.T) {
	openssl, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl is not available")
	}
	dir, stage := t.TempDir(), t.TempDir()
	makeCert := func(dir, key, cert, cn string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), openssl, "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "2", "-subj", "/CN="+cn,
			"-keyout", filepath.Join(dir, key), "-out", filepath.Join(dir, cert))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("openssl fixture: %v: %s", err, out)
		}
	}
	makeCert(dir, "example.test.key", "example.test.crt", "old.example.test")
	makeCert(stage, "key.pem", "chain.pem", "new.example.test")
	read := func(dir, name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	oldCert, oldKey := read(dir, "example.test.crt"), read(dir, "example.test.key")
	publish := func(test, reload string) error {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", publishHTTP01Command(stage, dir, "example.test", test, reload))
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	}
	if err := publish("false", ""); err == nil || read(dir, "example.test.crt") != oldCert || read(dir, "example.test.key") != oldKey {
		t.Fatalf("nginx -t failed without restoring live pair: %v", err)
	}
	if err := publish("true", "false"); err == nil || read(dir, "example.test.crt") != oldCert || read(dir, "example.test.key") != oldKey {
		t.Fatalf("nginx reload failed without restoring live pair: %v", err)
	}
	if err := publish("true", "true"); err != nil || read(dir, "example.test.crt") != read(stage, "chain.pem") || read(dir, "example.test.key") != read(stage, "key.pem") {
		t.Fatalf("new cert pair was not promoted: %v", err)
	}
	if err := publish("false", "false"); err != nil {
		t.Fatalf("identical cert pair should not reload Nginx: %v", err)
	}
}
