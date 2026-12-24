// Package server agent 的 loopback HTTP 服务。
// 单机合并部署时 agent 进程内嵌运行（127.0.0.1 随机端口），多节点远程部署时由 cmd/agent 独立启动——
// 两种形态对 core 暴露完全一致的 HTTP 协议。
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/ypanel/agent/internal/compose"
	"github.com/ypanel/agent/internal/dockerx"
	"github.com/ypanel/agent/internal/files"
	"github.com/ypanel/agent/internal/sysinfo"
	"github.com/ypanel/shared/errs"
	"os"
	"strings"
)

// Config 服务配置。
type Config struct {
	Token      string // PSK，Authorization: Bearer 校验；空则拒绝启动
	ListenAddr string // 监听地址；空 = 127.0.0.1:0（合并部署 loopback 随机端口）
	ComposeDir string // compose 托管目录；空 = /opt/ypanel/compose
}

// Server agent HTTP 服务。
type Server struct {
	cfg     Config
	sys     *sysinfo.Collector
	files   *files.Manager
	dock    *dockerx.Manager
	compose *compose.Manager
	srv     *http.Server
}

// New 创建服务并启动采样器。
func New(cfg Config) *Server {
	composeDir := cfg.ComposeDir
	if composeDir == "" {
		composeDir = "/opt/ypanel/compose"
	}
	m := &Server{
		cfg:   cfg,
		sys:   sysinfo.New(2, 1800), // 2s 采样，保留 1 小时
		files: files.New(filesRootsFromEnv()), // YPANEL_FILES_ROOTS 未设时全盘管理
		dock:  dockerx.New(),
	}
	// 目录创建失败时 compose 为 nil，接口层降级为能力不可用
	m.compose, _ = compose.New(composeDir, m.dock)
	return m
}

// Start 启动服务，立即返回实际监听地址（http://addr）；wait 阻塞至服务退出。
func (s *Server) Start(ctx context.Context) (base string, wait func(), err error) {
	if s.cfg.Token == "" {
		return "", nil, errors.New("agent token 不能为空")
	}
	s.sys.Start(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /agent/v1/health", s.handleHealth)
	mux.HandleFunc("GET /agent/v1/sysinfo/overview", s.auth(s.handleOverview))
	mux.HandleFunc("GET /agent/v1/sysinfo/history", s.auth(s.handleHistory))
	mux.HandleFunc("GET /agent/v1/files/list", s.auth(s.handleFileList))
	mux.HandleFunc("GET /agent/v1/files/read", s.auth(s.handleFileRead))
	mux.HandleFunc("GET /agent/v1/files/download", s.auth(s.handleFileDownload))
	mux.HandleFunc("POST /agent/v1/files/write", s.auth(s.handleFileWrite))
	mux.HandleFunc("POST /agent/v1/files/mkdir", s.auth(s.handleFileMkdir))
	mux.HandleFunc("POST /agent/v1/files/rename", s.auth(s.handleFileRename))
	mux.HandleFunc("POST /agent/v1/files/copy", s.auth(s.handleFileCopy))
	mux.HandleFunc("POST /agent/v1/files/delete", s.auth(s.handleFileDelete))
	mux.HandleFunc("POST /agent/v1/files/upload", s.auth(s.handleFileUpload))
	mux.HandleFunc("GET /agent/v1/docker/containers", s.auth(s.handleDockerList))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/{action}", s.auth(s.handleDockerAction))
	mux.HandleFunc("GET /agent/v1/docker/containers/{id}/logs", s.auth(s.handleDockerLogs))
	mux.HandleFunc("POST /agent/v1/docker/logs/search", s.auth(s.handleDockerLogsSearch))
	mux.HandleFunc("GET /agent/v1/logs/vl/discover", s.auth(s.handleVLDiscover))
	mux.HandleFunc("POST /agent/v1/logs/vl/query", s.auth(s.handleVLQuery))
	// 容器内文件管理（tar 归档 + 容器内 exec，见 dockerx/cfiles.go）
	mux.HandleFunc("GET /agent/v1/docker/containers/{id}/files/list", s.auth(s.handleContainerFileList))
	mux.HandleFunc("GET /agent/v1/docker/containers/{id}/files/read", s.auth(s.handleContainerFileRead))
	mux.HandleFunc("GET /agent/v1/docker/containers/{id}/files/download", s.auth(s.handleContainerFileDownload))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/files/write", s.auth(s.handleContainerFileWrite))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/files/mkdir", s.auth(s.handleContainerFileMkdir))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/files/rename", s.auth(s.handleContainerFileRename))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/files/delete", s.auth(s.handleContainerFileDelete))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/files/chmod", s.auth(s.handleContainerFileChmod))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/files/chown", s.auth(s.handleContainerFileChown))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/files/upload", s.auth(s.handleContainerFileUpload))
	mux.HandleFunc("GET /agent/v1/terminal", s.auth(s.handleTerminal))
	mux.HandleFunc("GET /agent/v1/compose/projects", s.auth(s.handleComposeList))
	mux.HandleFunc("GET /agent/v1/compose/topology", s.auth(s.handleComposeTopology))
	mux.HandleFunc("POST /agent/v1/src2compose/clone-tmp", s.auth(s.handleSrc2ComposePreview))
	mux.HandleFunc("POST /agent/v1/src2compose/clone", s.auth(s.handleSrc2ComposeClone))
	mux.HandleFunc("GET /agent/v1/src2compose/detect", s.auth(s.handleSrc2ComposeDetect))
	mux.HandleFunc("GET /agent/v1/compose/config", s.auth(s.handleComposeConfig))
	mux.HandleFunc("POST /agent/v1/compose/config", s.auth(s.handleComposeWrite))
	mux.HandleFunc("POST /agent/v1/compose/up", s.auth(s.handleComposeUp))
	mux.HandleFunc("POST /agent/v1/compose/down", s.auth(s.handleComposeDown))
	mux.HandleFunc("GET /agent/v1/compose/logs", s.auth(s.handleComposeLogs))
	mux.HandleFunc("POST /agent/v1/compose/service-action", s.auth(s.handleComposeServiceAction))
	mux.HandleFunc("DELETE /agent/v1/compose/projects/{name}", s.auth(s.handleComposeProjectDelete))
	mux.HandleFunc("GET /agent/v1/runtime/php/fpm-status", s.auth(s.handleRuntimeFpmStatus))
	mux.HandleFunc("POST /agent/v1/files/chmod", s.auth(s.handleFileChmod))
	// M38：回收站
	mux.HandleFunc("POST /agent/v1/files/trash", s.auth(s.handleFileTrash))
	mux.HandleFunc("GET /agent/v1/files/trash/list", s.auth(s.handleFileTrashList))
	mux.HandleFunc("POST /agent/v1/files/trash/restore", s.auth(s.handleFileTrashRestore))
	mux.HandleFunc("POST /agent/v1/files/trash/purge", s.auth(s.handleFileTrashPurge))
	mux.HandleFunc("POST /agent/v1/files/trash/clear", s.auth(s.handleFileTrashClear))
	mux.HandleFunc("POST /agent/v1/files/chown", s.auth(s.handleFileChown))
	mux.HandleFunc("GET /agent/v1/files/owners", s.auth(s.handleFileOwners))
	mux.HandleFunc("POST /agent/v1/files/compress", s.auth(s.handleFileCompress))
	mux.HandleFunc("POST /agent/v1/files/decompress", s.auth(s.handleFileDecompress))
	mux.HandleFunc("GET /agent/v1/files/search", s.auth(s.handleFileSearch))
	mux.HandleFunc("POST /agent/v1/exec", s.auth(s.handleExec))
	mux.HandleFunc("POST /agent/v1/exec/stream", s.auth(s.handleExecStream))
	mux.HandleFunc("GET /agent/v1/processes", s.auth(s.handleProcessList))
	mux.HandleFunc("POST /agent/v1/processes/kill", s.auth(s.handleProcessKill))
	mux.HandleFunc("GET /agent/v1/services", s.auth(s.handleServiceList))
	mux.HandleFunc("GET /agent/v1/docker/images", s.auth(s.handleDockerImageList))
	mux.HandleFunc("POST /agent/v1/docker/images/pull", s.auth(s.handleDockerImagePull))
	mux.HandleFunc("POST /agent/v1/docker/images/pull/stream", s.auth(s.handleDockerImagePullStream))
	// {id...} 多段匹配：镜像引用含斜杠（registry/namespace/name:tag），单段 {id} 会路由 miss 报 404
	mux.HandleFunc("DELETE /agent/v1/docker/images/{id...}", s.auth(s.handleDockerImageRemove))
	mux.HandleFunc("POST /agent/v1/docker/images/prune", s.auth(s.handleDockerImagesPrune))
	mux.HandleFunc("GET /agent/v1/docker/networks", s.auth(s.handleDockerNetworkList))
	mux.HandleFunc("POST /agent/v1/docker/networks/{name}", s.auth(s.handleDockerNetworkCreate))
	mux.HandleFunc("DELETE /agent/v1/docker/networks/{name}", s.auth(s.handleDockerNetworkRemove))
	mux.HandleFunc("GET /agent/v1/docker/volumes", s.auth(s.handleDockerVolumeList))
	mux.HandleFunc("POST /agent/v1/docker/volumes/{name}", s.auth(s.handleDockerVolumeCreate))
	mux.HandleFunc("DELETE /agent/v1/docker/volumes/{name}", s.auth(s.handleDockerVolumeRemove))
	mux.HandleFunc("POST /agent/v1/docker/volumes/prune", s.auth(s.handleDockerVolumesPrune))
	mux.HandleFunc("GET /agent/v1/docker/usage", s.auth(s.handleDockerUsage))
	mux.HandleFunc("POST /agent/v1/docker/buildcache/prune", s.auth(s.handleDockerBuildCachePrune))
	mux.HandleFunc("GET /agent/v1/disk/usage", s.auth(s.handleDiskUsageTree))
	mux.HandleFunc("GET /agent/v1/docker/containers/{id}/inspect", s.auth(s.handleDockerContainerInspect))
	mux.HandleFunc("GET /agent/v1/docker/containers/{id}/stats", s.auth(s.handleDockerContainerStats))
	mux.HandleFunc("GET /agent/v1/docker/containers/{id}/rootfs", s.auth(s.handleDockerContainerRootfs))
	mux.HandleFunc("GET /agent/v1/docker/containers/{id}/exec", s.auth(s.handleDockerExecWS))
	mux.HandleFunc("POST /agent/v1/docker/containers", s.auth(s.handleDockerContainerCreate))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/recreate", s.auth(s.handleDockerContainerRecreate))
	mux.HandleFunc("POST /agent/v1/docker/containers/{id}/update", s.auth(s.handleDockerContainerUpdate))
	mux.HandleFunc("DELETE /agent/v1/docker/containers/{id}", s.auth(s.handleDockerContainerRemove))
	mux.HandleFunc("POST /agent/v1/docker/containers/prune", s.auth(s.handleDockerContainersPrune))
	// M55 磁盘空间保护：批量停容器（改写重启策略）与按快照恢复
	mux.HandleFunc("POST /agent/v1/docker/guard/stopall", s.auth(s.handleDockerGuardStopAll))
	mux.HandleFunc("POST /agent/v1/docker/guard/restore", s.auth(s.handleDockerGuardRestore))
	mux.HandleFunc("GET /agent/v1/docker/daemon-config", s.auth(s.handleDockerDaemonConfig))
	mux.HandleFunc("PUT /agent/v1/docker/daemon-config", s.auth(s.handleDockerDaemonConfig))
	mux.HandleFunc("GET /agent/v1/docker/registry", s.auth(s.handleRegistryList))
	mux.HandleFunc("PUT /agent/v1/docker/registry", s.auth(s.handleRegistrySet))
	mux.HandleFunc("DELETE /agent/v1/docker/registry", s.auth(s.handleRegistryRemove))
	mux.HandleFunc("POST /agent/v1/sysmanage", s.auth(s.handleSysManage))
	mux.HandleFunc("GET /agent/v1/compose/scan", s.auth(s.handleComposeScan))
	mux.HandleFunc("POST /agent/v1/services/{name}/{action}", s.auth(s.handleServiceAction))

	ln, err := net.Listen("tcp", s.listenAddr())
	if err != nil {
		return "", nil, fmt.Errorf("agent 监听失败: %w", err)
	}
	s.srv = &http.Server{Handler: mux}
	base = "http://" + ln.Addr().String()

	go func() {
		<-ctx.Done()
		_ = s.srv.Close()
	}()
	slog.Info("agent server started", "addr", base)
	served := make(chan error, 1)
	go func() {
		served <- s.srv.Serve(ln)
	}()
	return base, func() {
		if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("agent server exited", "err", err)
		}
	}, nil
}

func (s *Server) listenAddr() string {
	if s.cfg.ListenAddr != "" {
		return s.cfg.ListenAddr
	}
	return "127.0.0.1:0"
}

// auth Bearer PSK 校验（constant time 比较）。
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.Token)) != 1 {
			writeErr(w, errs.ErrForbidden)
			return
		}
		next(w, r)
	}
}

func bearerToken(r *http.Request) string {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) > len(prefix) && h[:len(prefix)] == prefix {
		return h[len(prefix):]
	}
	return ""
}

// ---- 响应辅助 ----

func writeOK[T any](w http.ResponseWriter, data T) {
	setJSONContentType(w)
	_ = json.NewEncoder(w).Encode(errs.RespOK(data))
}

func writeOKEmpty(w http.ResponseWriter) {
	writeOK(w, struct{}{})
}

func writeErr(w http.ResponseWriter, err error) {
	setJSONContentType(w)
	var be *errs.Error
	if errors.As(err, &be) {
		_ = json.NewEncoder(w).Encode(errs.RespErr(be))
		return
	}
	slog.Error("agent internal error", "err", err)
	_ = json.NewEncoder(w).Encode(errs.RespErr(errs.ErrInternal))
}

func setJSONContentType(w http.ResponseWriter) {
	if w.Header().Get("Content-Type") != "application/x-ndjson" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
}

func slogWarn(msg string, err error) {
	if err != nil {
		slog.Warn(msg, "err", err)
	}
}

// filesRootsFromEnv 读取 YPANEL_FILES_ROOTS（逗号分隔白名单根目录）。
// 未设置或为空 = 全盘管理（单机面板默认形态）；设置后文件管理仅可访问白名单内目录。
func filesRootsFromEnv() []string {
	raw := strings.TrimSpace(os.Getenv("YPANEL_FILES_ROOTS"))
	if raw == "" {
		return nil
	}
	var roots []string
	for _, r := range strings.Split(raw, ",") {
		if r = strings.TrimSpace(r); r != "" {
			roots = append(roots, r)
		}
	}
	return roots
}
