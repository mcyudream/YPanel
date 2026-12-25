// Package dockerx 基于 Docker 官方 SDK 的容器管理。
// Docker 未安装/守护进程不可达时能力降级：Available()=false，接口返回能力错误。
package dockerx

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

// Manager Docker 管理器。
type Manager struct {
	cli  *client.Client
	once struct {
		cli *client.Client
		err error
	}
}

// socketCandidates 常见 docker socket 路径。
var socketCandidates = []string{
	"/var/run/docker.sock",
	"/run/docker.sock",
}

// New 创建管理器；首次调用探测 socket。
func New() *Manager { return &Manager{} }

func (m *Manager) getClient() (*client.Client, error) {
	if m.once.cli != nil {
		return m.once.cli, nil
	}
	if m.once.err != nil {
		return nil, m.once.err
	}
	// B19：DOCKER_HOST 优先（tcp://host:port / unix:///path / ssh://user@host）
	if dh := strings.TrimSpace(os.Getenv("DOCKER_HOST")); dh != "" {
		cli, err := client.NewClientWithOpts(
			client.WithHost(dh),
			client.WithAPIVersionNegotiation(),
		)
		if err == nil {
			if _, perr := cli.Ping(context.Background(), client.PingOptions{}); perr == nil {
				m.once.cli = cli
				m.once.err = nil
				return cli, nil
			}
		}
	}
	for _, sock := range socketCandidates {
		if _, err := os.Stat(sock); err != nil {
			continue
		}
		host := "unix://" + filepath.Clean(sock)
		cli, err := client.NewClientWithOpts(
			client.WithHost(host),
			client.WithAPIVersionNegotiation(),
		)
		if err != nil {
			continue
		}
		pingCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := cli.Ping(pingCtx, client.PingOptions{}); err != nil {
			_ = cli.Close()
			continue
		}
		m.once.cli = cli
		return cli, nil
	}
	m.once.err = errs.ErrAgentDisabled
	return nil, m.once.err
}

// Available 探测 Docker 是否可用（带 1s 缓存语义：进程内首次探测后固定）。
func (m *Manager) Available() bool {
	cli, err := m.getClient()
	return cli != nil && err == nil
}

// List 容器列表（含已停止）。
func (m *Manager) List(ctx context.Context) ([]dto.ContainerItem, error) {
	cli, err := m.getClient()
	if err != nil {
		return nil, err
	}
	list, err := cli.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, errs.Wrapc(errs.CodeFileOpFailed, "docker list: "+err.Error())
	}
	out := make([]dto.ContainerItem, 0, len(list.Items))
	for _, c := range list.Items {
		item := dto.ContainerItem{
			ID:      shortID(c.ID),
			Name:    containerName(c.Names),
			Image:   c.Image,
			State:   string(c.State),
			Status:  c.Status,
			Command: c.Command,
			Created: time.Unix(c.Created, 0),
			Labels:  c.Labels,
		}
		for _, p := range c.Ports {
			hostPort := ""
			if p.PublicPort > 0 {
				hostPort = strconv.FormatUint(uint64(p.PublicPort), 10)
			}
			item.Ports = append(item.Ports, dto.PortBinding{
				HostIP:        p.IP.String(),
				HostPort:      hostPort,
				ContainerPort: strconv.FormatUint(uint64(p.PrivatePort), 10),
				Proto:         p.Type,
			})
		}
		out = append(out, item)
	}
	return out, nil
}

// ListCompose 返回编排查询所需的容器摘要。项目名为空时查询所有 Compose 容器。
func (m *Manager) ListCompose(ctx context.Context, project string) ([]dto.ContainerItem, error) {
	cli, err := m.getClient()
	if err != nil {
		return nil, err
	}
	label := LabelComposeProject
	if project != "" {
		label += "=" + project
	}
	list, err := cli.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: make(client.Filters).Add("label", label),
	})
	if err != nil {
		return nil, errs.Wrapc(errs.CodeFileOpFailed, "docker list: "+err.Error())
	}
	out := make([]dto.ContainerItem, 0, len(list.Items))
	for _, c := range list.Items {
		out = append(out, dto.ContainerItem{
			Name:   containerName(c.Names),
			Image:  c.Image,
			State:  string(c.State),
			Labels: c.Labels,
		})
	}
	return out, nil
}

// Action 容器电源操作（start/stop/restart 白名单由入参校验层保证）。
func (m *Manager) Action(ctx context.Context, id, action string) error {
	cli, err := m.getClient()
	if err != nil {
		return err
	}
	stopTimeoutSecs := 30
	switch action {
	case "start":
		if _, err := cli.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
			// 保留 daemon 原始错误细节（如挂载缺失/端口冲突），前端直接展示
			return errs.Wrapc(errs.CodeFileOpFailed, "启动容器失败: "+err.Error())
		}
	case "stop":
		if _, err := cli.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &stopTimeoutSecs}); err != nil {
			return errs.Wrapc(errs.CodeFileOpFailed, "停止容器失败: "+err.Error())
		}
	case "restart":
		if _, err := cli.ContainerRestart(ctx, id, client.ContainerRestartOptions{Timeout: &stopTimeoutSecs}); err != nil {
			return errs.Wrapc(errs.CodeFileOpFailed, "重启容器失败: "+err.Error())
		}
	default:
		return errs.ErrBadRequest
	}
	return nil
}

// LogsOptions 容器日志读取参数。
type LogsOptions struct {
	Tail       string
	Follow     bool
	Timestamps bool
	Since      string // RFC3339 / unix 秒 / 相对时长，透传 docker；空 = 不限
	Until      string // 空 = 至今
}

// Logs 读取容器日志。Follow 时持续写入 w 直到 ctx 取消。
func (m *Manager) Logs(ctx context.Context, id string, opt LogsOptions, w io.Writer) error {
	cli, err := m.getClient()
	if err != nil {
		return err
	}
	opts := client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     opt.Follow,
		Tail:       opt.Tail,
		Timestamps: opt.Timestamps,
		Since:      opt.Since,
		Until:      opt.Until,
	}
	reader, err := cli.ContainerLogs(ctx, id, opts)
	if err != nil {
		return errs.Wrapc(errs.CodeFileOpFailed, "docker logs: "+err.Error())
	}
	defer func() { _ = reader.Close() }()

	// docker 多路复用流（非 TTY 容器）带 8 字节帧头，用官方 stdcopy 还原为纯文本流
	if _, err := stdcopy.StdCopy(w, w, reader); err != nil && ctx.Err() == nil {
		return errs.Wrapc(errs.CodeFileOpFailed, "docker logs copy: "+err.Error())
	}
	return nil
}

// shortID 取 12 位短 ID。
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func containerName(names []string) string {
	if len(names) == 0 {
		return ""
	}
	// docker 返回形如 "/nginx"
	if names[0][0] == '/' {
		return names[0][1:]
	}
	return names[0]
}
