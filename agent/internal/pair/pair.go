// Package pair agent 与 core 的配对注册与心跳。
package pair

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ypanel/shared/errs"
)

// Credentials 落地凭据。
type Credentials struct {
	CoreURL string `json:"coreUrl"`
	Name    string `json:"name"`
	Token   string `json:"token"`
}

var nodeNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}[a-z0-9]$`)

const requestTimeout = 20 * time.Second

// Load 从凭据文件读取。
func Load(path string) (*Credentials, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Credentials
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if !validCredentials(&c) {
		return nil, fmt.Errorf("凭据文件不完整")
	}
	return &c, nil
}

// Save 写凭据文件（0600）。
func Save(path string, c *Credentials) error {
	if !validCredentials(c) {
		return fmt.Errorf("凭据文件不完整")
	}
	f, err := prepareCredentials(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	return commitCredentials(f, path, c)
}

func validCredentials(c *Credentials) bool {
	return c != nil && strings.TrimSpace(c.CoreURL) != "" && strings.TrimSpace(c.Name) != "" && strings.TrimSpace(c.Token) != ""
}

// 先检查落盘条件，再消费一次性配对码；临时文件与目标同目录，rename 不截断旧凭据。
func prepareCredentials(path string) (*os.File, error) {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("凭据路径不是普通文件")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.CreateTemp(filepath.Dir(path), ".agent-*.tmp")
}

func commitCredentials(f *os.File, path string, c *Credentials) error {
	if err := json.NewEncoder(f).Encode(c); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// PairAndSave 仅在配对成功且凭据持久化后返回成功；失败保留原文件。
func PairAndSave(ctx context.Context, path, coreURL, code, name, listenAddr, version string) (*Credentials, error) {
	if _, err := validatePairInput(coreURL, code, name, listenAddr); err != nil {
		return nil, err
	}
	f, err := prepareCredentials(path)
	if err != nil {
		return nil, fmt.Errorf("无法准备凭据文件（尚未发送配对请求）: %w", err)
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	cred, err := Pair(ctx, coreURL, code, name, listenAddr, version)
	if err != nil {
		return nil, err
	}
	if err := commitCredentials(f, path, cred); err != nil {
		return nil, fmt.Errorf("配对已完成但凭据保存失败，请重新生成配对码重试: %w", err)
	}
	return cred, nil
}

// PairRequest 配对请求。
type PairRequest struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Addr     string `json:"addr"`
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Version  string `json:"version"`
}

// PairResponse 配对响应。
type PairResponse struct {
	Token             string `json:"token"`
	HeartbeatInterval int    `json:"heartbeatInterval"`
}

func validatePairInput(coreURL, code, name, listenAddr string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(coreURL), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("主面板地址需为 http(s)://主机:端口，不含账号、查询参数或安全入口参数")
	}
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("配对码为空，请在主面板「节点管理 → 添加节点」生成")
	}
	if !nodeNamePattern.MatchString(name) {
		return nil, fmt.Errorf("节点名不合法（小写字母开头，小写字母/数字/连字符，3~32 位且末尾为字母或数字）")
	}
	_, port, err := net.SplitHostPort(listenAddr)
	n, convErr := strconv.Atoi(port)
	if err != nil || convErr != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("agent 监听地址需为 主机:端口，端口范围 1~65535")
	}
	return u, nil
}

// DefaultName 将主机名转为 core 可接受的节点名；显式传入的名称仍严格校验。
func DefaultName(hostname string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(hostname) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
			b.WriteRune(c)
		} else {
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if len(name) < 3 || name[0] < 'a' || name[0] > 'z' {
		name = "node-" + name
	}
	if len(name) > 32 {
		name = name[:32]
	}
	return strings.TrimRight(name, "-")
}

// advertiseAddr 使用指定监听地址；通配监听时按到 core 的真实路由探测，支持域名与 IPv6。
func advertiseAddr(ctx context.Context, coreURL *url.URL, listenAddr string) (string, error) {
	host, port, _ := net.SplitHostPort(listenAddr)
	if host != "" && host != "0.0.0.0" && host != "::" {
		return "http://" + net.JoinHostPort(host, port), nil
	}
	corePort := coreURL.Port()
	if corePort == "" {
		corePort = "80"
		if coreURL.Scheme == "https" {
			corePort = "443"
		}
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	network := "udp"
	if host == "0.0.0.0" {
		network = "udp4"
	}
	conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(coreURL.Hostname(), corePort))
	if err != nil {
		return "", fmt.Errorf("无法探测到主面板的路由，请检查网络或显式指定 --addr: %w", err)
	}
	defer func() { _ = conn.Close() }()
	local := conn.LocalAddr().(*net.UDPAddr)
	return "http://" + net.JoinHostPort(local.IP.String(), port), nil
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       requestTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Pair 执行配对，返回凭据。
func Pair(ctx context.Context, coreURL, code, name, listenAddr, version string) (*Credentials, error) {
	u, err := validatePairInput(coreURL, code, name, listenAddr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	hostname, _ := os.Hostname()
	addr, err := advertiseAddr(ctx, u, listenAddr)
	if err != nil {
		return nil, err
	}
	req := PairRequest{
		Code: strings.ToUpper(strings.TrimSpace(code)), Name: name,
		Addr:     addr,
		Hostname: hostname,
		OS:       goos(), Arch: goarch(), Version: version,
	}
	var env struct {
		Code    *int         `json:"code"`
		Data    PairResponse `json:"data"`
		Message string       `json:"message"`
	}
	body, _ := json.Marshal(req)
	httpReq, err := http.NewRequestWithContext(ctx, "POST", u.String()+"/api/v1/pair", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := newHTTPClient().Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("连接 core 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("主面板配对接口 HTTP %d；请检查面板根地址（不含安全入口）、反向代理和 IP 白名单", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&env); err != nil {
		return nil, fmt.Errorf("主面板未返回有效 JSON 配对响应，请检查面板根地址与反向代理")
	}
	if env.Code == nil {
		return nil, fmt.Errorf("主面板 JSON 配对响应缺少业务状态码")
	}
	if *env.Code != 0 {
		message := strings.ReplaceAll(env.Message, req.Code, "[配对码]")
		message = strings.ReplaceAll(message, code, "[配对码]")
		return nil, fmt.Errorf("配对失败: %s", message)
	}
	if strings.TrimSpace(env.Data.Token) == "" {
		return nil, fmt.Errorf("主面板配对响应缺少 token，未保存凭据")
	}
	return &Credentials{CoreURL: u.String(), Name: name, Token: env.Data.Token}, nil
}

// HeartbeatLoop 心跳循环：成功返回（节点被删/凭据失效）时结束；网络错误重试。
// 心跳携带 agent 版本，core 侧刷新节点 Version（agent 升级重启后首个心跳即同步新版本）。
func HeartbeatLoop(ctx context.Context, cred *Credentials, version string, interval time.Duration, onFatal func(error)) {
	client := newHTTPClient()
	t := time.NewTicker(interval)
	defer t.Stop()
	exec := func() error {
		req, err := http.NewRequestWithContext(ctx, "POST",
			strings.TrimRight(cred.CoreURL, "/")+"/api/v1/pair/heartbeat?"+url.Values{"name": {cred.Name}, "version": {version}}.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+cred.Token)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode == http.StatusOK {
			var env struct {
				Code int `json:"code"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&env); err == nil && env.Code == errs.CodeForbidden {
				return fmt.Errorf("节点已被 core 移除")
			}
			return nil
		}
		return fmt.Errorf("心跳 HTTP %d", resp.StatusCode)
	}
	for {
		if err := exec(); err != nil {
			// 403 类致命错误（节点被删）退出；网络类静默重试
			if strings.Contains(err.Error(), "被 core 移除") {
				onFatal(err)
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// 运行时信息辅助。
func goos() string   { return runtimeGOOS }
func goarch() string { return runtimeGOARCH }
