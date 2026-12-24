package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/core/internal/service"
	"github.com/ypanel/shared/errs"
	"gorm.io/gorm"
)

func TestStoreInstalledMetadataAPI(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "metadata.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.AppStoreApp{}, &model.AppStoreInstall{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.AppStoreInstall{SourceID: 1, Key: "demo", Name: "demo", Version: "1", ComposeProject: "app-demo", NodeID: "7"}).Error; err != nil {
		t.Fatal(err)
	}
	a := &StoreAPI{Store: service.NewStoreService(db, nil, nil, nil, nil, nil, nil, t.TempDir())}
	for _, tc := range []struct {
		name, query, allowed string
		code, count          int
	}{
		{"显式节点", "node=7", "7", 0, 1},
		{"节点别名", "nodeId=7", "7", 0, 1},
		{"默认本机", "", "local", 0, 0},
		{"拒绝越权", "node=7", "local", errs.CodeForbidden, 0},
		{"拒绝冲突", "node=7&nodeId=8", "7", errs.CodeBadRequest, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			ctx := rbac.WithCaller(t.Context(), rbac.Caller{NodeSet: map[string]struct{}{tc.allowed: {}}})
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/store/installed?view=metadata&"+tc.query, nil).WithContext(ctx)
			a.Installed(c)
			var out struct {
				Code int             `json:"code"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Code != tc.code {
				t.Fatalf("轻量接口响应错误: %s, %v", w.Body.String(), err)
			}
			if out.Code == 0 {
				var rows []service.StoreInstallMetadata
				if err := json.Unmarshal(out.Data, &rows); err != nil || len(rows) != tc.count {
					t.Fatalf("轻量列表内容错误: %s, %v", out.Data, err)
				}
			}
		})
	}
}
