package service

import (
	"context"
	"strings"
	"time"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/errs"
)

// StoreInstallMetadata 应用卡片所需的安装元数据；不查询 agent，不读取安装参数或凭据。
type StoreInstallMetadata struct {
	ID             uint      `json:"id"`
	SourceID       uint      `json:"sourceId"`
	Key            string    `json:"key"`
	Name           string    `json:"name"`
	Remark         string    `json:"remark"`
	Version        string    `json:"version"`
	ComposeProject string    `json:"composeProject"`
	NodeID         string    `json:"nodeId"`
	CreatedAt      time.Time `json:"createdAt"`
	AppName        string    `json:"appName"`
	IconURL        string    `json:"iconUrl"`
}

// InstalledMetadata 只读取指定节点的安装记录及同源应用名称/图标，避免全节点状态聚合阻塞列表。
func (s *StoreService) InstalledMetadata(ctx context.Context, nodeID string) ([]StoreInstallMetadata, error) {
	nodeID = normalizeNodeID(strings.TrimSpace(nodeID))
	caller, hasCaller := rbac.CallerFrom(ctx)
	if hasCaller && !caller.AllNodes {
		if _, allowed := caller.NodeSet[nodeID]; !allowed {
			return nil, errs.New(errs.CodeForbidden, "error.nodeForbidden", "无该节点的操作权限")
		}
	}
	q := s.db.WithContext(ctx).Model(&model.AppStoreInstall{}).
		Select(`app_store_installs.id, app_store_installs.source_id, app_store_installs.key,
			app_store_installs.name, app_store_installs.remark, app_store_installs.version,
			app_store_installs.compose_project, app_store_installs.created_at,
			COALESCE(NULLIF(app_store_installs.node_id, ''), 'local') AS node_id,
			COALESCE(NULLIF(app.title, ''), app.name, '') AS app_name,
			COALESCE(app.icon_url, '') AS icon_url`).
		Joins("LEFT JOIN app_store_apps AS app ON app.source_id = app_store_installs.source_id AND app.key = app_store_installs.key")
	if nodeID == "local" {
		q = q.Where("app_store_installs.node_id IN ?", []string{"", "local"})
	} else {
		q = q.Where("app_store_installs.node_id = ?", nodeID)
	}
	if hasCaller && caller.Assigned() {
		q = q.Where("app_store_installs.owner_id IN ?", []uint{0, caller.UserID})
	}
	out := make([]StoreInstallMetadata, 0)
	if err := q.Order("app_store_installs.id DESC").Scan(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}
