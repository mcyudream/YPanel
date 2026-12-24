// aitools_web.go AI 联网查询工具（M33）：web_search（Bing 搜索结果抓取）+ fetch_url（网页正文提取）。
// 出站逐跳校验目标，并固定通过校验的 IP。
package service

import (
	"context"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ypanel/shared/dto"
)

var (
	wsTitleRe     = regexp.MustCompile(`(?s)<h2><a[^>]*href="(http[^"]+)"[^>]*>(.*?)</a>`)
	wsSnipRe      = regexp.MustCompile(`(?s)<p class="b_lineclamp[^"]*">(.*?)</p>`)
	scriptBlockRe = regexp.MustCompile(`(?s)<(script|style)[^>]*>.*?</(script|style)>`)
	anyTagRe      = regexp.MustCompile(`<[^>]+>`)
)

// Dial the same public addresses that were checked, including on redirects.
func webLookupClient() *http.Client {
	transport := &http.Transport{}
	dialer := net.Dialer{Timeout: 8 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !aiPublicIP(ip) {
				return nil, fmt.Errorf("该网址解析到非公网地址")
			}
		}
		err = fmt.Errorf("无法连接到该网址")
		for _, ip := range ips {
			var conn net.Conn
			conn, err = dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, err
	}
	return &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 || req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
				return fmt.Errorf("网页重定向无效")
			}
			return nil
		},
	}
}

func stripTags(s string) string {
	s = scriptBlockRe.ReplaceAllString(s, " ")
	s = anyTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

// aiToolsWeb 联网查询模块。
func (s *AIService) aiToolsWeb(ctx context.Context) []aiToolDef {
	return []aiToolDef{
		{
			Name: "web_search", Module: aiModWeb, Risk: aiRiskRead,
			Desc: "外部联网搜索（Bing，查软件文档/报错资料/最佳实践）。input JSON：{\"query\":\"搜索关键词\",\"limit\":8}。返回标题/链接/摘要列表；仅作资料参考，面板内操作仍用面板工具。",
			Parameters: schObj(map[string]any{
				"query": schStr("搜索关键词（可用引号精确匹配）"), "limit": schInt("结果条数，默认 8 上限 15"),
			}, "query"),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					Query string `json:"query"`
					Limit int    `json:"limit"`
				}](input)
				if err != nil {
					return "", err
				}
				if strings.TrimSpace(p.Query) == "" {
					return "", fmt.Errorf("缺少 query")
				}
				if p.Limit < 1 || p.Limit > 15 {
					p.Limit = 8
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://cn.bing.com/search?q="+urlQueryEscape(p.Query)+"&count="+fmt.Sprint(p.Limit), nil)
				if err != nil {
					return "", err
				}
				req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
				req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
				client := webLookupClient()
				defer client.CloseIdleConnections()
				resp, err := client.Do(req)
				if err != nil {
					return "", fmt.Errorf("搜索请求失败（检查面板机外网连通）: %w", err)
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					return "", fmt.Errorf("搜索返回 HTTP %d", resp.StatusCode)
				}
				buf, err := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
				if err != nil {
					return "", err
				}
				reportToolPhase(ctx, dto.ToolProgress{Phase: "parse"})
				page := string(buf)
				titles := wsTitleRe.FindAllStringSubmatch(page, -1)
				snips := wsSnipRe.FindAllStringSubmatch(page, -1)
				if len(titles) == 0 {
					return "未获取到搜索结果（页面结构变化或被限流），可稍后重试或用 fetch_url 直接抓取已知文档地址", nil
				}
				type item struct {
					Title string `json:"title"`
					URL   string `json:"url"`
					Snip  string `json:"snippet"`
				}
				items := make([]item, 0, len(titles))
				for i, t := range titles {
					if strings.Contains(t[1], "bing.com") || strings.Contains(t[1], "microsoft.com/bing") {
						continue
					}
					snip := ""
					if i < len(snips) {
						snip = stripTags(snips[i][1])
					}
					items = append(items, item{Title: stripTags(t[2]), URL: t[1], Snip: truncText(snip, 200)})
					if len(items) >= p.Limit {
						break
					}
				}
				if len(items) == 0 {
					return "未解析到有效结果", nil
				}
				return toolOut(map[string]any{"items": items, "total": len(items)})
			},
		},
		{
			Name: "fetch_url", Module: aiModWeb, Risk: aiRiskRead,
			Desc: "抓取网页并提取纯文本，返回最终 url 和 content（仅 HTTP/HTTPS 公网地址）。input JSON：{\"url\":\"https://...\",\"maxChars\":8000}",
			Parameters: schObj(map[string]any{
				"url": schStr("完整网页地址"), "maxChars": schInt("返回正文上限字符，默认 8000"),
			}, "url"),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					URL      string `json:"url"`
					MaxChars int    `json:"maxChars"`
				}](input)
				if err != nil {
					return "", err
				}
				if !strings.HasPrefix(p.URL, "http://") && !strings.HasPrefix(p.URL, "https://") {
					return "", fmt.Errorf("仅支持 http/https")
				}
				// SSRF 防护：目标主机必须解析到公网（拒绝内网/回环/保留地址）
				if u, perr := url.Parse(p.URL); perr != nil || u.Hostname() == "" || u.User != nil {
					return "", fmt.Errorf("URL 不合法")
				}
				if p.MaxChars < 500 || p.MaxChars > 20000 {
					p.MaxChars = 8000
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
				if err != nil {
					return "", err
				}
				req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
				client := webLookupClient()
				defer client.CloseIdleConnections()
				resp, err := client.Do(req)
				if err != nil {
					return "", fmt.Errorf("抓取失败: %w", err)
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					return "", fmt.Errorf("HTTP %d", resp.StatusCode)
				}
				buf, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
				if err != nil {
					return "", err
				}
				reportToolPhase(ctx, dto.ToolProgress{Phase: "parse"})
				text := stripTags(string(buf))
				return toolOut(map[string]string{"content": truncText(text, p.MaxChars), "url": resp.Request.URL.String()})
			},
		},
	}
}

func urlQueryEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, " ", "+"), "%", "%25")
}
