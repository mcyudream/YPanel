package service

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/errs"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newStoreMetadataTestService(t *testing.T) *StoreService {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "metadata.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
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
	// 故意不提供 NodeService：轻量列表必须完全不访问节点，包括离线节点。
	return &StoreService{db: db}
}

func seedStoreMetadata(t *testing.T, s *StoreService) {
	t.Helper()
	apps := []model.AppStoreApp{
		{SourceID: 1, Key: "demo", Name: "source-one", Title: "First source", IconURL: "https://example.com/one.png"},
		{SourceID: 2, Key: "demo", Name: "source-two", IconURL: "package/icon.png"},
	}
	installs := []model.AppStoreInstall{
		{SourceID: 1, Key: "demo", Name: "legacy", Version: "1", ComposeProject: "same-project", NodeID: "", OwnerID: 0},
		{SourceID: 2, Key: "demo", Name: "mine", Version: "2", ComposeProject: "mine", NodeID: "local", OwnerID: 5},
		{SourceID: 1, Key: "demo", Name: "other-owner", Version: "1", ComposeProject: "hidden", NodeID: "local", OwnerID: 6},
		{SourceID: 2, Key: "demo", Name: "remote", Version: "3", ComposeProject: "same-project", NodeID: "7", OwnerID: 5},
		{SourceID: 1, Key: "demo", Name: "other-node", Version: "1", ComposeProject: "same-project", NodeID: "8", OwnerID: 5},
		{SourceID: 3, Key: "removed", Name: "missing-meta", Version: "1", ComposeProject: "removed", NodeID: "7", OwnerID: 0},
	}
	for i := range installs {
		installs[i].ParamsJSON = `{"PASSWORD":"must-not-leak"}`
		installs[i].OptionsJSON = `{"extraHosts":["private-host"]}`
	}
	if err := s.db.Create(&apps).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&installs).Error; err != nil {
		t.Fatal(err)
	}
}

func TestStoreInstalledMetadataNodeOwnerAndSource(t *testing.T) {
	s := newStoreMetadataTestService(t)
	seedStoreMetadata(t, s)
	for _, tc := range []struct {
		name, node string
		caller     rbac.Caller
		want       int
	}{
		{"本机旧空节点与显式节点", "", rbac.Caller{AllNodes: true}, 3},
		{"只显示公共和本人", "local", rbac.Caller{UserID: 5, DataScope: "assigned", NodeSet: map[string]struct{}{"local": {}}}, 2},
		{"跨节点同名与丢失商店元数据", "7", rbac.Caller{UserID: 5, DataScope: "assigned", NodeSet: map[string]struct{}{"7": {}}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := s.InstalledMetadata(rbac.WithCaller(t.Context(), tc.caller), tc.node)
			if err != nil || len(rows) != tc.want {
				t.Fatalf("结果错误: %+v, %v", rows, err)
			}
			for _, row := range rows {
				if row.NodeID != normalizeNodeID(tc.node) {
					t.Fatalf("跨节点记录混入: %+v", row)
				}
				if row.SourceID == 1 && (row.AppName != "First source" || row.IconURL != "https://example.com/one.png") {
					t.Fatalf("标题或图标关联错误: %+v", row)
				}
				if row.SourceID == 2 && (row.AppName != "source-two" || row.IconURL != "package/icon.png") {
					t.Fatalf("同 key 不同来源串用元数据: %+v", row)
				}
				if row.SourceID == 3 && (row.AppName != "" || row.IconURL != "") {
					t.Fatalf("元数据缺失不应丢记录或误关联: %+v", row)
				}
			}
			raw, err := json.Marshal(rows)
			if err != nil || strings.Contains(string(raw), "must-not-leak") || strings.Contains(string(raw), "params") || strings.Contains(string(raw), "private-host") {
				t.Fatalf("轻量列表不应携带参数或凭据: %s, %v", raw, err)
			}
		})
	}
	ctx := rbac.WithCaller(t.Context(), rbac.Caller{NodeSet: map[string]struct{}{"7": {}}})
	if _, err := s.InstalledMetadata(ctx, "8"); errs.From(err).Code != errs.CodeForbidden {
		t.Fatalf("服务层未校验实际节点: %v", err)
	}
}

func TestStoreInstalledMetadataEmptyAndFailure(t *testing.T) {
	s := newStoreMetadataTestService(t)
	rows, err := s.InstalledMetadata(t.Context(), "local")
	raw, _ := json.Marshal(rows)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("空数据必须返回数组: %s, %v", raw, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.InstalledMetadata(ctx, "local"); err == nil {
		t.Fatal("取消请求不能返回成功空列表")
	}
	if err := s.db.Migrator().DropTable(&model.AppStoreApp{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InstalledMetadata(t.Context(), "local"); err == nil {
		t.Fatal("数据库读取失败不能伪装成空列表")
	}
}

func TestStoreInstalledMetadataAITool(t *testing.T) {
	s := newStoreMetadataTestService(t)
	seedStoreMetadata(t, s)
	for _, tool := range (&AIService{store: s}).aiToolsStore(context.Background()) {
		if tool.Name != "list_installed_apps" {
			continue
		}
		ctx := rbac.WithCaller(t.Context(), rbac.Caller{UserID: 5, DataScope: "assigned", NodeSet: map[string]struct{}{"7": {}}})
		out, err := tool.Fn(ctx, `{"metadataOnly":true,"node":"7"}`)
		var result struct {
			Total int                    `json:"total"`
			Items []StoreInstallMetadata `json:"items"`
		}
		if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Total != 2 || len(result.Items) != 2 {
			t.Fatalf("AI 轻量查询失败: %s, %v", out, err)
		}
		if _, err := tool.Fn(ctx, `{"metadataOnly":true,"node":"8"}`); errs.From(err).Code != errs.CodeForbidden {
			t.Fatalf("AI 必须使用执行时的调用者节点范围: %v", err)
		}
		return
	}
	t.Fatal("缺少已安装应用工具")
}
