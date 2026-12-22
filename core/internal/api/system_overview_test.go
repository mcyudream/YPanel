package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/core/internal/service"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

func TestSystemOverviewGPUNodeRoutingAndCompatibility(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "nodes.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sql.Close() })
	if err := db.AutoMigrate(&model.Node{}); err != nil {
		t.Fatal(err)
	}
	fixture := func(host string, gpu *dto.GPUSnapshot) string {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/agent/v1/sysinfo/overview" || r.Header.Get("Authorization") != "Bearer fixture" {
				t.Error("unexpected agent request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(dto.Resp[dto.SystemOverview]{Data: dto.SystemOverview{Hostname: host, GPU: gpu}})
		}))
		t.Cleanup(srv.Close)
		node := &model.Node{Name: host, Addr: srv.URL, Token: "fixture"}
		if err := db.Create(node).Error; err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(node.ID)
	}
	zero := float64(0)
	modern := fixture("modern", &dto.GPUSnapshot{Devices: []dto.GPUDevice{{PCIAddress: "0000:01:00.0", Name: "NVIDIA fixture", Utilization: &zero}}})
	legacy := fixture("legacy", nil)
	nodes, err := service.NewNodeService(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	a := &SystemAPI{Nodes: nodes}
	for _, tc := range []struct {
		name, query, allowed, host string
		code                       int
		gpu                        bool
	}{
		{"node", "?node=" + modern, modern, "modern", 0, true},
		{"nodeId", "?nodeId=" + modern, modern, "modern", 0, true},
		{"legacy", "?nodeId=" + legacy, legacy, "legacy", 0, false},
		{"denied", "?node=" + modern, legacy, "", errs.CodeForbidden, false},
		{"default without local scope", "", legacy, "", 0, false},
		{"unknown", "?node=9999", "9999", "", errs.CodeNotFound, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			ctx := rbac.WithCaller(t.Context(), rbac.Caller{NodeSet: map[string]struct{}{tc.allowed: {}}})
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/system/overview"+tc.query, nil).WithContext(ctx)
			a.Overview(c)
			var out dto.Resp[dto.SystemOverview]
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Code != tc.code {
				t.Fatalf("unexpected response: %s, %v", w.Body.String(), err)
			}
			if tc.code != 0 {
				return
			}
			if (tc.host != "" && out.Data.Hostname != tc.host) || (out.Data.GPU != nil) != tc.gpu {
				t.Fatalf("unexpected node or GPU snapshot: %+v", out.Data)
			}
			if tc.gpu && (len(out.Data.GPU.Devices) != 1 || out.Data.GPU.Devices[0].Utilization == nil || *out.Data.GPU.Devices[0].Utilization != 0) {
				t.Fatalf("GPU zero reading lost: %+v", out.Data.GPU)
			}
		})
	}
}
