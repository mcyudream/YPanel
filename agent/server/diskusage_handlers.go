// 磁盘占用分析 handlers。
package server

import (
	"encoding/json"
	"net/http"

	"github.com/ypanel/agent/internal/diskusage"
	"github.com/ypanel/shared/dto"
)

// toolProgress is opt-in. Older callers still receive one JSON envelope.
func toolProgress(w http.ResponseWriter, r *http.Request) func(dto.ToolProgress) {
	var report func(dto.ToolProgress)
	if r.URL.Query().Get("progress") == "1" {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("X-Accel-Buffering", "no")
		w.Header().Set("Cache-Control", "no-store")
		enc := json.NewEncoder(w)
		var failed bool
		report = func(p dto.ToolProgress) {
			if failed {
				return
			}
			if err := enc.Encode(map[string]any{"progress": p}); err != nil {
				failed = true
				return
			}
			_ = http.NewResponseController(w).Flush()
		}
	}
	return report
}

// handleDiskUsageTree GET /agent/v1/disk/usage?path=/var[&refresh=1]（du 语义目录占用；24h 缓存，refresh=1 绕过）
func (s *Server) handleDiskUsageTree(w http.ResponseWriter, r *http.Request) {
	report := toolProgress(w, r)
	out, err := diskusage.TreeWithProgress(r.Context(), r.URL.Query().Get("path"), r.URL.Query().Get("refresh") == "1", report)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, out)
}
