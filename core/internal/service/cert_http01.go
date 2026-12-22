package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"path"
	"strings"
	"time"

	"github.com/ypanel/core/internal/agentclient"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

const (
	challengeDNS01  = "dns-01"
	challengeHTTP01 = "http-01"
	http01URLPrefix = "/.well-known/acme-challenge/"
	http01Webroot   = nginxWwwDir + "/.ypanel-acme"
	// Only passed on HTTP-01 commands (not at acme.sh install). No dot or colon in the
	// final component: the existing acme.sh cron in its default cert home does not scan it.
	http01CertHome = "/root/.acme.sh/ypanel-http01"
	http01Location = `    location ^~ /.well-known/acme-challenge/ {
        if ($request_uri !~ "^/\.well-known/acme-challenge/[A-Za-z0-9_-]+$") { return 404; }
        root /var/www/.ypanel-acme;
        default_type text/plain;
        auth_basic off;
        allow all;
        limit_except GET { deny all; }
        disable_symlinks on;
        try_files $uri =404;
    }
`
)

func writeSiteHTTPReturn(b *strings.Builder, id uint, port int, names, directive string, http01 bool) {
	fmt.Fprintf(b, "# ypanel-site:%d\nserver {\n    listen %d;\n    server_name %s;\n", id, port, names)
	if http01 {
		b.WriteString(http01Location)
		fmt.Fprintf(b, "    location / { return %s; }\n", directive)
	} else {
		fmt.Fprintf(b, "    return %s;\n", directive)
	}
	b.WriteString("}\n\n")
}

func challengeType(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "", challengeDNS01:
		return challengeDNS01, nil
	case challengeHTTP01:
		return challengeHTTP01, nil
	default:
		return "", errs.Wrap(errs.ErrBadRequest, "验证方式仅支持 dns-01 或 http-01")
	}
}

func http01Domains(main, alts string) ([]string, error) {
	names := append([]string{main}, strings.FieldsFunc(alts, func(r rune) bool { return r == '\n' || r == ',' || r == ';' })...)
	out := make([]string, 0, len(names))
	seen := map[string]bool{}
	for i, name := range names {
		d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
		if d == "" && i != 0 {
			continue
		}
		if strings.Contains(d, "*") {
			return nil, errs.Wrap(errs.ErrBadRequest, "HTTP-01 不能签发通配符域名，请改用 DNS-01")
		}
		if len(d) > 253 || net.ParseIP(d) != nil || !domainPattern.MatchString(d) {
			return nil, errs.Wrap(errs.ErrBadRequest, "HTTP-01 域名不合法: "+name)
		}
		for _, label := range strings.Split(d, ".") {
			if len(label) > 63 {
				return nil, errs.Wrap(errs.ErrBadRequest, "HTTP-01 域名标签过长: "+d)
			}
		}
		if !seen[d] {
			out = append(out, d)
			seen[d] = true
		}
	}
	if len(out) > 100 {
		return nil, errs.Wrap(errs.ErrBadRequest, "HTTP-01 一张证书最多支持 100 个域名")
	}
	return out, nil
}

func checkHTTP01Caller(ctx context.Context, requireSiteWrite bool) error {
	caller, scoped := rbac.CallerFrom(ctx)
	if !scoped {
		return nil
	}
	if !rbac.Match(caller.PermSet, "cert:write") || requireSiteWrite && !rbac.Match(caller.PermSet, "site:write") {
		return errs.Wrap(errs.ErrForbidden, "无 HTTP-01 证书管理权限")
	}
	if _, local := caller.NodeSet["local"]; !caller.AllNodes && !local {
		return errs.New(errs.CodeForbidden, "error.nodeForbidden", "无本机节点的操作权限")
	}
	return nil
}

func (s *CertificateService) http01Sites(ctx context.Context, domains []string, deployIDs []uint) (map[string]model.Site, error) {
	if err := checkHTTP01Caller(ctx, true); err != nil {
		return nil, err
	}
	caller, scoped := rbac.CallerFrom(ctx)
	owned := func(site model.Site) bool {
		return !scoped || !caller.Assigned() || site.OwnerID == 0 || site.OwnerID == caller.UserID
	}
	var sites []model.Site
	if err := s.db.WithContext(ctx).Where("enabled = ? AND node_id IN ?", true, []string{"", "local"}).Find(&sites).Error; err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(domains))
	for _, d := range domains {
		wanted[d] = true
	}
	matched := make(map[string]model.Site, len(domains))
	var eligibleDeploy = map[uint]bool{}
	for _, site := range sites {
		if !siteNamePattern.MatchString(site.Name) {
			continue
		}
		names := append([]string{site.Domain}, parseSiteMeta(&site).ExtraDomains...)
		for _, n := range names {
			d := strings.ToLower(strings.TrimSuffix(n, "."))
			if !wanted[d] {
				continue
			}
			if owned(site) && wanted[strings.ToLower(strings.TrimSuffix(site.Domain, "."))] {
				eligibleDeploy[site.ID] = true
			}
			// HTTPS redirect/deny vhosts have a separate 80 listener. For other sites
			// only an existing standard HTTP port is in scope; no new port is opened.
			if site.Port != 80 && (site.CertDomain == "" || parseHTTPS(&site).HTTPMode == "both") {
				continue
			}
			if other, exists := matched[d]; exists && other.ID != site.ID {
				return nil, errs.Wrap(errs.ErrBadRequest, "HTTP-01 域名的本机站点绑定有冲突: "+d)
			}
			matched[d] = site
		}
	}
	for _, d := range domains {
		if site, ok := matched[d]; !ok || !owned(site) {
			return nil, errs.Wrap(errs.ErrBadRequest, "HTTP-01 域名须绑定到可管理的本机已启用站点，并通过 80 端口提供验证: "+d)
		}
	}
	for _, id := range deployIDs {
		if !eligibleDeploy[id] {
			return nil, errs.Wrap(errs.ErrBadRequest, "HTTP-01 只能部署到可管理的本机已启用站点，且证书须覆盖站点域名")
		}
	}
	return matched, nil
}

// prepareHTTP01Route 只验证既有公网入口对应的本机 vhost，不停止 nginx、不临时抢占 80。
// curl 的目的地址固定为 agent 所在主机的 loopback，只替换已经校验的 Host，不跟随跳转。
func (s *CertificateService) prepareHTTP01Route(ctx context.Context, logf TaskLogf, domains []string, sites map[string]model.Site) error {
	ac, err := s.sites.client()
	if err != nil {
		return err
	}
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(nonce[:])
	probePath := path.Join(http01Webroot, http01URLPrefix, token)
	if err := s.sites.writeViaFiles(ctx, probePath, token); err != nil {
		return fmt.Errorf("准备 HTTP-01 验证目录: %w", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := agentclient.DoJSON[dto.FileDeleteReq, struct{}](ac, cleanup, "POST", "/agent/v1/files/delete", &dto.FileDeleteReq{Paths: []string{probePath}}); err != nil {
			slog.Warn("清理 HTTP-01 探测文件失败")
		}
	}()

	checked := make(map[uint]bool)
	for _, d := range domains {
		if s.checkHTTP01Route(ctx, d, token) {
			continue
		}
		site := sites[d]
		if !checked[site.ID] {
			checked[site.ID] = true
			if err := s.upgradeHTTP01Site(ctx, ac, &site); err != nil {
				return err
			}
			// nginx -s reload signals the master; a request can still reach the old worker.
			for range 3 {
				if s.checkHTTP01Route(ctx, d, token) {
					break
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(200 * time.Millisecond):
				}
			}
		}
		if s.checkHTTP01Route(ctx, d, token) {
			continue
		}
		return errs.Wrap(errs.ErrBadRequest, "HTTP-01 验证路径无法从本机 80 端口访问: "+d+"；请检查 Nginx 监听、站点访问规则及验证目录映射")
	}
	if logf != nil {
		logf("info", "HTTP-01 本机路由验证通过，请确保所有域名的公网 TCP 80（含 A/AAAA 或 CDN）均指向该路径")
	}
	return nil
}

func (s *CertificateService) checkHTTP01Route(ctx context.Context, domain, token string) bool {
	for _, loopback := range []string{"127.0.0.1", "[::1]"} {
		cmd := "curl -qfsS --noproxy '*' --max-time 2 --max-filesize 4096 -H " + shQuote("Host: "+domain) +
			" " + shQuote("http://"+loopback+http01URLPrefix+token)
		if out, err := s.run(ctx, cmd, 3); err == nil && !out.TimedOut && out.ExitCode == 0 && out.Output == token {
			return true
		}
	}
	return false
}

func (s *CertificateService) upgradeHTTP01Site(ctx context.Context, ac *agentclient.Client, site *model.Site) error {
	current, err := agentclient.GetJSON[dto.FileReadResp](ac, ctx, "/agent/v1/files/read?path="+escapeURL(s.sites.siteConfigPath(site)))
	if err != nil {
		return fmt.Errorf("读取站点 %s 的 Nginx 配置: %w", site.Name, err)
	}
	for _, ssl := range []bool{site.CertDomain != "", site.CertDomain == ""} {
		before, after := renderSiteConf(site, ssl, false), renderSiteConf(site, ssl, true)
		if s.sites.nginxMode() == "host" {
			before, after = hostPathMap.Replace(before), hostPathMap.Replace(after)
		}
		if current.Content == before && before != after {
			return s.sites.writeConfIfUnchanged(ctx, site, after, &current.Content)
		}
		if current.Content == after {
			return nil
		}
	}
	return errs.Wrap(errs.ErrBadRequest, "站点 "+site.Name+" 的现有 Nginx 配置未自动改写；请确认 TCP 80 的站点块在 "+http01URLPrefix+" 提供 YPanel 验证目录（容器 /var/www/.ypanel-acme，宿主 "+http01Webroot+"）")
}

func http01ACMEKey(key string) (length, eccArg string, err error) {
	switch key {
	case "ec-256", "ec-384":
		return key, " --ecc", nil
	case "rsa-2048", "rsa-3072", "rsa-4096":
		return strings.TrimPrefix(key, "rsa-"), "", nil
	default:
		return "", "", errs.Wrap(errs.ErrBadRequest, "HTTP-01 ACME 密钥类型不合法")
	}
}

func http01CertCommand(action, domain, key string) (string, error) {
	_, ecc, err := http01ACMEKey(key)
	if err != nil {
		return "", err
	}
	return acmeEnv + acmeBin + " --cert-home " + http01CertHome + " " + action + " -d " + shQuote(domain) + ecc, nil
}

// installHTTP01Cert uses a private deployment directory so acme.sh's next --renew
// never writes directly over nginx's in-use cert/key, including on CA or reload failure.
func (s *CertificateService) installHTTP01Cert(ctx context.Context, c *model.Certificate, reload bool) error {
	if !certNamePattern.MatchString(c.CertName) || c.CertName != c.Domain {
		return errs.Wrap(errs.ErrBadRequest, "HTTP-01 证书名称不合法")
	}
	cmd, err := http01CertCommand("--install-cert", c.Domain, c.ACMEKeyType)
	if err != nil {
		return err
	}
	stage := path.Join(http01CertHome, ".deploy", c.CertName)
	cmd = "umask 077; mkdir -p " + shQuote(stage) + " && " + cmd +
		" --key-file " + shQuote(path.Join(stage, "key.pem")) +
		" --fullchain-file " + shQuote(path.Join(stage, "chain.pem"))
	out, err := s.run(ctx, cmd, 60)
	if err != nil {
		return err
	}
	if out.TimedOut || out.ExitCode != 0 {
		return errs.Wrapc(errs.CodeFileOpFailed, "HTTP-01 安装证书失败: "+acmeErrLine(out.Output))
	}
	s.sites.confMu.Lock()
	defer s.sites.confMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	test, apply := "", ""
	if reload {
		test, apply = s.sites.nginxReloadCommands()
		// Leave time for the EXIT trap to restore the previous pair before the
		// agent's exec timeout would kill the entire command group.
		test = "timeout -k 2s 20s sh -c " + shQuote(test)
		apply = "timeout -k 2s 20s sh -c " + shQuote(apply)
	}
	// Once started, let this bounded transaction finish even if the API task is
	// canceled, rather than killing it midway between the two file replacements.
	publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 70*time.Second)
	defer cancel()
	out, err = s.run(publishCtx, publishHTTP01Command(stage, nginxCertDir, c.CertName, test, apply), 60)
	if err != nil {
		return err
	}
	if out.TimedOut || out.ExitCode != 0 {
		return errs.Wrapc(errs.CodeFileOpFailed, "HTTP-01 部署证书失败: "+acmeErrLine(out.Output))
	}
	return nil
}

// The shell side works on the nginx host (same embedded agent as the certificate store).
// Temporary and live files are on the same filesystem. Verify the staged pair before
// publishing, and on failure restore both previous files before returning an error.
func publishHTTP01Command(stage, dir, name, test, reload string) string {
	return "stage=" + shQuote(stage) + "; dir=" + shQuote(dir) + "; name=" + shQuote(name) + `
set -eu
umask 077
mkdir -p -- "$dir"
work=$(mktemp -d "$dir/.ypanel-http01.XXXXXXXX")
key="$dir/$name.key"
cert="$dir/$name.crt"
changed=0
finish() {
    status=$?
    trap - EXIT
    if [ "$changed" = 1 ]; then
        if [ -f "$work/old.key" ]; then
            mv -fT -- "$work/old.key" "$key" || exit 1
        else
            rm -f -- "$key" || exit 1
        fi
        if [ -f "$work/old.crt" ]; then
            mv -fT -- "$work/old.crt" "$cert" || exit 1
        else
            rm -f -- "$cert" || exit 1
        fi
    fi
    rm -rf -- "$work"
    exit "$status"
}
trap finish EXIT
cp -- "$stage/key.pem" "$work/new.key"
cp -- "$stage/chain.pem" "$work/new.crt"
openssl x509 -in "$work/new.crt" -noout -checkend 0 >/dev/null
openssl x509 -in "$work/new.crt" -noout -pubkey > "$work/cert.pub"
openssl pkey -in "$work/new.key" -passin pass: -pubout > "$work/key.pub"
cmp -s "$work/cert.pub" "$work/key.pub" || { echo 'HTTP-01 certificate and private key do not match' >&2; exit 1; }
# acme.sh can skip a new order but still have a newer staged pair from a
# prior successful order. Publish that pair, but never reload identical files.
if cmp -s "$work/new.key" "$key" && cmp -s "$work/new.crt" "$cert"; then exit 0; fi
if [ -e "$key" ]; then cp -p -- "$key" "$work/old.key"; fi
if [ -e "$cert" ]; then cp -p -- "$cert" "$work/old.crt"; fi
changed=1
mv -fT -- "$work/new.key" "$key"
mv -fT -- "$work/new.crt" "$cert"
` + test + "\n" + reload + "\nchanged=0\n"
}

// A user who manages custom nginx configuration can still issue/import normally, but
// optional automatic HTTPS binding must never overwrite that configuration.
func (s *CertificateService) applyHTTP01Cert(ctx context.Context, site *model.Site, c *model.Certificate) error {
	ac, err := s.sites.client()
	if err != nil {
		return err
	}
	old, err := agentclient.GetJSON[dto.FileReadResp](ac, ctx, "/agent/v1/files/read?path="+escapeURL(s.sites.siteConfigPath(site)))
	if err != nil {
		return err
	}
	matches := false
	for _, includeChallenge := range []bool{true, false} {
		for _, ssl := range []bool{false, true} {
			generated := renderSiteConf(site, ssl, includeChallenge)
			if s.sites.nginxMode() == "host" {
				generated = hostPathMap.Replace(generated)
			}
			matches = matches || old.Content == generated
		}
	}
	if !matches {
		return errs.Wrap(errs.ErrBadRequest, "不覆盖自定义 Nginx 配置；请在现有配置中手动绑定证书")
	}
	updated := *site
	updated.CertID, updated.CertDomain = c.ID, c.CertName
	content := renderSiteConf(&updated, true, true)
	if err := s.sites.writeConfIfUnchanged(ctx, &updated, content, &old.Content); err != nil {
		return err
	}
	result := s.db.WithContext(ctx).Model(site).Where("updated_at = ?", site.UpdatedAt).
		Updates(map[string]any{"cert_id": c.ID, "cert_domain": c.CertName})
	if result.Error != nil || result.RowsAffected != 1 {
		err := result.Error
		if err == nil {
			err = errs.Wrap(errs.ErrBadRequest, "站点已变更，请检查后重新绑定证书")
		}
		if s.sites.nginxMode() == "host" {
			content = hostPathMap.Replace(content)
		}
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 40*time.Second)
		defer cancel()
		if restoreErr := s.sites.writeConfIfUnchanged(rollback, site, old.Content, &content); restoreErr != nil {
			return fmt.Errorf("%w；恢复站点配置失败: %v", err, restoreErr)
		}
		return err
	}
	return nil
}

func (s *CertificateService) renewHTTP01(ctx context.Context, logf TaskLogf, c *model.Certificate, force bool) error {
	domains, err := http01Domains(c.Domain, strings.Join(loadAltDomains(c.AltDomains), ","))
	if err != nil {
		return err
	}
	sites, err := s.http01Sites(ctx, domains, nil)
	if err != nil {
		return err
	}
	if err := s.prepareHTTP01Route(ctx, logf, domains, sites); err != nil {
		return err
	}
	cmd, err := http01CertCommand("--renew", c.Domain, c.ACMEKeyType)
	if err != nil {
		return err
	}
	if force {
		cmd += " --force"
	}
	out, code, err := s.runStream(ctx, cmd, 600, logf)
	if err != nil {
		return err
	}
	skipped := code == 2 && !force && strings.Contains(out, "Skipping. Next renewal time is")
	if !skipped {
		if err := s.db.WithContext(ctx).Model(c).Update("issue_log", out).Error; err != nil {
			return err
		}
	}
	if code != 0 && !skipped {
		return errs.Wrapc(errs.CodeFileOpFailed, "HTTP-01 续签失败: "+acmeErrLine(out))
	}
	// Even if the CA order was skipped, an earlier renewal may have succeeded
	// while its live deployment was rolled back. Retry deployment, not the order.
	if err := s.installHTTP01Cert(ctx, c, true); err != nil {
		return err
	}
	// Probe a fresh copy so a stale expiry cannot be reported as a successful renewal.
	fresh := *c
	fresh.Status, fresh.NotAfter = "", nil
	s.probe(ctx, &fresh)
	if fresh.NotAfter == nil || !fresh.NotAfter.After(time.Now()) {
		return errs.Wrapc(errs.CodeFileOpFailed, "HTTP-01 续签后的证书未通过有效期检查")
	}
	refreshCertStatus(&fresh)
	return s.db.WithContext(ctx).Model(c).Updates(map[string]any{
		"issuer": fresh.Issuer, "not_after": fresh.NotAfter, "status": fresh.Status,
	}).Error
}

// StartHTTP01Renewal only handles HTTP-01 records; acme.sh's legacy cron still owns DNS-01.
func (s *CertificateService) StartHTTP01Renewal(ctx context.Context) {
	go func() {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				s.scheduleHTTP01Renewals(ctx)
				timer.Reset(24 * time.Hour)
			}
		}
	}()
}

func (s *CertificateService) scheduleHTTP01Renewals(ctx context.Context) {
	var rows []model.Certificate
	if err := s.db.WithContext(ctx).Select("id", "cert_name", "provider", "challenge_type").
		Where("provider = ? AND challenge_type = ? AND auto_renew = ? AND not_after <= ?", "acme", challengeHTTP01, true, time.Now().Add(30*24*time.Hour)).
		Find(&rows).Error; err != nil {
		slog.Warn("HTTP-01 自动续签查询失败", "err", err)
		return
	}
	for _, c := range rows {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.startCertRenewTask(ctx, &c, false); err != nil {
			slog.Warn("HTTP-01 自动续签任务未启动", "certId", c.ID, "err", err)
		}
	}
}
