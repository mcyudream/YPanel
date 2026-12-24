// Docker 管理扩展 handlers（镜像/网络/卷/容器详情/清理）。
package server

import (
	"encoding/json"
	"github.com/ypanel/shared/dto"
	"io"
	"net/http"
	"time"

	"github.com/ypanel/agent/internal/dockerx"
	"github.com/ypanel/shared/errs"
)

func (s *Server) dockerOK() bool { return s.dock != nil }

func writeDockerErr(w http.ResponseWriter, err error) {
	writeErr(w, err)
}

// handleDockerImageList GET /agent/v1/docker/images
func (s *Server) handleDockerImageList(w http.ResponseWriter, r *http.Request) {
	if !s.dockerOK() {
		writeErr(w, errs.ErrAgentDisabled)
		return
	}
	list, err := s.dock.ImageList(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, list)
}

// handleDockerImagePull POST /agent/v1/docker/images/pull {ref}
func (s *Server) handleDockerImagePull(w http.ResponseWriter, r *http.Request) {
	if !s.dockerOK() {
		writeErr(w, errs.ErrAgentDisabled)
		return
	}
	req, err := decodeBody[struct {
		Ref string `json:"ref" binding:"required"`
	}](r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var out string
	if report := toolProgress(w, r); report != nil {
		var last time.Time
		err = s.dock.ImagePullStream(r.Context(), req.Ref, func(text string) {
			out = text
			if time.Since(last) >= 250*time.Millisecond {
				report(dto.ToolProgress{Phase: "pull", Detail: text})
				last = time.Now()
			}
		})
	} else {
		out, err = s.dock.ImagePull(r.Context(), req.Ref)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]string{"output": out})
}

// handleDockerImagePullStream POST /agent/v1/docker/images/pull/stream {ref}
// NDJSON chunked 流式响应（全程 HTTP 200，错误走事件行）：{"text":...} 进度 / {"error":...} 失败 / {"done":true} 完成。
// 旧版 core 只调非流式端点，本端点供新版 core 的任务日志实时滚动。
func (s *Server) handleDockerImagePullStream(w http.ResponseWriter, r *http.Request) {
	if !s.dockerOK() {
		writeErr(w, errs.ErrAgentDisabled)
		return
	}
	req, err := decodeBody[struct {
		Ref string `json:"ref" binding:"required"`
	}](r)
	if err != nil {
		writeErr(w, err)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, errs.Wrapc(errs.CodeFileOpFailed, "当前连接不支持流式响应"))
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	fl.Flush()
	enc := json.NewEncoder(w)
	perr := s.dock.ImagePullStream(r.Context(), req.Ref, func(text string) {
		_ = enc.Encode(map[string]any{"text": text})
		fl.Flush()
	})
	if perr != nil {
		_ = enc.Encode(map[string]any{"error": perr.Error()})
		fl.Flush()
		return
	}
	_ = enc.Encode(map[string]any{"done": true})
	fl.Flush()
}

// handleDockerImageRemove DELETE /agent/v1/docker/images/{id}
func (s *Server) handleDockerImageRemove(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	if err := s.dock.ImageRemove(r.Context(), r.PathValue("id"), force); err != nil {
		writeErr(w, err)
		return
	}
	writeOKEmpty(w)
}

// handleDockerImagesPrune POST /agent/v1/docker/images/prune
func (s *Server) handleDockerImagesPrune(w http.ResponseWriter, r *http.Request) {
	out, err := s.dock.ImagesPrune(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]string{"output": out})
}

// handleDockerNetworkList GET /agent/v1/docker/networks
func (s *Server) handleDockerNetworkList(w http.ResponseWriter, r *http.Request) {
	list, err := s.dock.NetworkList(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, list)
}

// handleDockerNetworkCreate POST /agent/v1/docker/networks/{name} {driver}
func (s *Server) handleDockerNetworkCreate(w http.ResponseWriter, r *http.Request) {
	driver := "bridge"
	var body struct {
		Driver string `json:"driver"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	if body.Driver != "" {
		driver = body.Driver
	}
	if err := s.dock.NetworkCreate(r.Context(), r.PathValue("name"), driver); err != nil {
		writeDockerErr(w, err)
		return
	}
	writeOKEmpty(w)
}

// handleDockerNetworkRemove DELETE /agent/v1/docker/networks/{name}
func (s *Server) handleDockerNetworkRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.dock.NetworkRemove(r.Context(), r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	writeOKEmpty(w)
}

// handleDockerVolumeList GET /agent/v1/docker/volumes
func (s *Server) handleDockerVolumeList(w http.ResponseWriter, r *http.Request) {
	list, err := s.dock.VolumeList(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, list)
}

// handleDockerVolumeCreate POST /agent/v1/docker/volumes/{name}
func (s *Server) handleDockerVolumeCreate(w http.ResponseWriter, r *http.Request) {
	if err := s.dock.VolumeCreate(r.Context(), r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	writeOKEmpty(w)
}

// handleDockerVolumeRemove DELETE /agent/v1/docker/volumes/{name}
func (s *Server) handleDockerVolumeRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.dock.VolumeRemove(r.Context(), r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	writeOKEmpty(w)
}

// handleDockerVolumesPrune POST /agent/v1/docker/volumes/prune
func (s *Server) handleDockerVolumesPrune(w http.ResponseWriter, r *http.Request) {
	out, err := s.dock.VolumesPrune(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]string{"output": out})
}

// handleDockerContainerInspect GET /agent/v1/docker/containers/{id}/inspect
func (s *Server) handleDockerContainerInspect(w http.ResponseWriter, r *http.Request) {
	raw, err := s.dock.ContainerInspectRaw(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, json.RawMessage(raw))
}

// handleDockerContainerStats GET /agent/v1/docker/containers/{id}/stats
func (s *Server) handleDockerContainerStats(w http.ResponseWriter, r *http.Request) {
	raw, err := s.dock.ContainerStatsRaw(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, raw)
}

// handleDockerContainerRootfs GET /agent/v1/docker/containers/{id}/rootfs
// 返回容器可写层宿主目录（overlay2 UpperDir），供无法启动的容器经宿主文件通道直读/修复。
func (s *Server) handleDockerContainerRootfs(w http.ResponseWriter, r *http.Request) {
	dir, err := s.dock.ContainerRootfsDir(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]string{"path": dir})
}

// handleDockerContainerRemove DELETE /agent/v1/docker/containers/{id}
func (s *Server) handleDockerContainerRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.dock.ContainerRemove(r.Context(), r.PathValue("id"), r.URL.Query().Get("force") == "1", r.URL.Query().Get("v") == "1"); err != nil {
		writeErr(w, err)
		return
	}
	writeOKEmpty(w)
}

// handleDockerContainersPrune POST /agent/v1/docker/containers/prune
func (s *Server) handleDockerContainersPrune(w http.ResponseWriter, r *http.Request) {
	out, err := s.dock.ContainersPrune(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]string{"output": out})
}

// handleDockerContainerCreate POST /agent/v1/docker/containers
func (s *Server) handleDockerContainerCreate(w http.ResponseWriter, r *http.Request) {
	if !s.dockerOK() {
		writeErr(w, errs.ErrAgentDisabled)
		return
	}
	req, err := decodeBody[dockerx.ContainerCreateReq](r)
	if err != nil {
		writeErr(w, err)
		return
	}
	id, err := s.dock.ContainerCreate(r.Context(), *req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]string{"id": id})
}

// handleDockerContainerRecreate POST /agent/v1/docker/containers/{id}/recreate
// 编辑保存：删除并按新参数重建同名容器（compose 管理的容器被拒绝）。
func (s *Server) handleDockerContainerRecreate(w http.ResponseWriter, r *http.Request) {
	if !s.dockerOK() {
		writeErr(w, errs.ErrAgentDisabled)
		return
	}
	req, err := decodeBody[dockerx.ContainerCreateReq](r)
	if err != nil {
		writeErr(w, err)
		return
	}
	id, err := s.dock.ContainerRecreate(r.Context(), r.PathValue("id"), *req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, map[string]string{"id": id})
}

// handleDockerContainerUpdate POST /agent/v1/docker/containers/{id}/update
// 资源限制/重启策略热更新（docker update，免重建）。
func (s *Server) handleDockerContainerUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.dockerOK() {
		writeErr(w, errs.ErrAgentDisabled)
		return
	}
	req, err := decodeBody[dockerx.ContainerUpdateReq](r)
	if err != nil {
		writeErr(w, err)
		return
	}
	warnings, err := s.dock.ContainerUpdateResources(r.Context(), r.PathValue("id"), *req)
	if err != nil {
		writeErr(w, err)
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeOK(w, map[string]any{"warnings": warnings})
}
