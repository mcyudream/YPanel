// Package agentclient core 访问 agent 的统一 HTTP 客户端。
// 合并部署（loopback）与远程部署（多节点）走同一实现，仅 BaseURL 不同。
package agentclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

// Client 单节点客户端。
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New 创建客户端（无超时：下载/日志为长流；各请求单独用 ctx 控时）。
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: baseURL,
		Token:   token,
		HTTP:    &http.Client{},
	}
}

func (c *Client) NewRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	return req, nil
}

// DoJSON 发起 JSON 请求并解包 dto.Resp[T]。
func DoJSON[Req any, Resp any](c *Client, ctx context.Context, method, path string, body *Req) (*Resp, error) {
	return DoWithProgress[Req, Resp](c, ctx, method, path, body, nil)
}

// DoWithProgress accepts NDJSON progress followed by one normal business envelope.
func DoWithProgress[Req any, Resp any](c *Client, ctx context.Context, method, path string, body *Req, report func(dto.ToolProgress)) (*Resp, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, errs.Wrap(errs.ErrBadRequest, err.Error())
		}
		rd = bytes.NewReader(b)
	}
	req, err := c.NewRequest(ctx, method, path, rd)
	if err != nil {
		return nil, errs.Wrap(errs.ErrAgentUnreach, err.Error())
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return readAgentResponse[Resp](c, req, report)
}

// GetJSON GET 快捷方式。
func GetJSON[Resp any](c *Client, ctx context.Context, path string) (*Resp, error) {
	return GetWithProgress[Resp](c, ctx, path, nil)
}

// GetWithProgress also accepts the one-envelope response of older agents.
func GetWithProgress[Resp any](c *Client, ctx context.Context, path string, report func(dto.ToolProgress)) (*Resp, error) {
	req, err := c.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrAgentUnreach, err.Error())
	}
	return readAgentResponse[Resp](c, req, report)
}

// DoStreamLines 发送 JSON body 并逐行读取 NDJSON 流式响应（chunked；每行即一条事件，不走业务信封）。
// onLine 返回 error 时中止读取并原样返回该错误；非 2xx 视为传输/路由层问题（含旧版 agent 无此端点的 404）。
func (c *Client) DoStreamLines(ctx context.Context, method, path string, body any, onLine func(line []byte) error) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return errs.Wrap(errs.ErrBadRequest, err.Error())
		}
		rd = bytes.NewReader(b)
	}
	req, err := c.NewRequest(ctx, method, path, rd)
	if err != nil {
		return errs.Wrap(errs.ErrAgentUnreach, err.Error())
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return errs.Wrap(errs.ErrAgentUnreach, err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		head, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return errs.Wrap(errs.ErrAgentUnreach, fmt.Sprintf("agent HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(head))))
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if err := onLine(line); err != nil {
			return err
		}
	}
	return sc.Err()
}

func doResp[Resp any](c *Client, req *http.Request) (*Resp, error) {
	return readAgentResponse[Resp](c, req, nil)
}

func readAgentResponse[Resp any](c *Client, req *http.Request, report func(dto.ToolProgress)) (*Resp, error) {
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, errs.Wrap(errs.ErrAgentUnreach, err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	// agent 业务错误返回 200 + 信封；非 2xx 一定是传输/路由层问题（404/502 等），
	// body 也不是 JSON（如 Go mux 的 "404 page not found"，会被解成误导性的
	// "cannot unmarshal number"），先按状态码拦截并带 body 摘要。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		head, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, errs.Wrap(errs.ErrAgentUnreach, fmt.Sprintf("agent HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(head))))
	}
	// 先解信封再解 data：agent 返回业务错误时 data 可能为空对象/空值，直接解目标类型会失败
	type envelope struct {
		Progress *dto.ToolProgress `json:"progress"`
		Code     *int              `json:"code"`
		Message  string            `json:"message"`
		Data     json.RawMessage   `json:"data"`
	}
	var env envelope
	decoder := json.NewDecoder(resp.Body)
	for {
		env = envelope{}
		if err := decoder.Decode(&env); err != nil {
			return nil, errs.Wrap(errs.ErrAgentUnreach, "agent 响应解析失败: "+err.Error())
		}
		if env.Progress == nil || report == nil || env.Code != nil {
			break
		}
		report(*env.Progress)
	}
	if env.Code != nil && *env.Code != 0 {
		// agent 侧鉴权失败（2001/2002）不能透传：会与面板会话语义混淆——
		// 前端/调用方按 2002 处理会误伤面板登录态。统一归为 agent 认证错误。
		if *env.Code == errs.CodeUnauthorized || *env.Code == errs.CodeForbidden {
			return nil, errs.New(errs.CodeAgentUnreach, "error.agentAuthFailed", "节点 agent 认证失败（token 不匹配），请重新配对该节点")
		}
		return nil, &errs.Error{Code: *env.Code, Message: env.Message}
	}
	if report != nil && (env.Code == nil || len(env.Data) == 0 || string(env.Data) == "null") {
		return nil, errs.Wrap(errs.ErrAgentUnreach, "agent 缺少最终结果")
	}
	var out Resp
	if len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, &out); err != nil {
			return nil, errs.Wrap(errs.ErrAgentUnreach, "agent 数据解析失败: "+err.Error())
		}
	}
	return &out, nil
}

// UploadFile 上传本地文件到 agent 指定目录。
func (c *Client) UploadFile(ctx context.Context, dir, localPath string) (string, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return "", errs.Wrap(errs.ErrBadRequest, err.Error())
	}
	defer func() { _ = f.Close() }()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, err := mw.CreateFormFile("file", filepath.Base(localPath))
		if err == nil {
			_, err = io.Copy(part, f)
		}
		_ = mw.Close()
		_ = pw.CloseWithError(err)
	}()
	req, err := c.NewRequest(ctx, http.MethodPost, "/agent/v1/files/upload?path="+dir, pr)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	out, err := doResp[map[string]string](c, req)
	if err != nil {
		return "", err
	}
	return (*out)["path"], nil
}

// WSURL 将 agent 的 WS 端点转为可拨号地址。
func (c *Client) WSURL(path string) string {
	wsScheme := "ws"
	base := c.BaseURL
	if strings.HasPrefix(base, "https://") {
		wsScheme, base = "wss", strings.TrimPrefix(base, "https://")
	}
	base = strings.TrimPrefix(base, "http://")
	return fmt.Sprintf("%s://%s%s", wsScheme, base, path)
}

// Header 返回鉴权头（WS 拨号用）。
func (c *Client) Header() http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+c.Token)
	return h
}
