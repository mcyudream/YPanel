package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ypanel/core/internal/middleware"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

func TestAgentUpgradeChecksTargetNodeScope(t *testing.T) {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.CtxNodeSet, map[string]struct{}{"1": {}})
	}, middleware.NodeScope())
	a := &NodeAPI{} // 无权时不能调用升级服务。
	r.POST("/api/v1/nodes/:id/upgrade-agent", a.UpgradeAgent)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/nodes/2/upgrade-agent", strings.NewReader(`{"source":"gitlab"}`)))
	var resp dto.Resp[json.RawMessage]
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Code != errs.CodeForbidden {
		t.Fatalf("unexpected response: %d %s (%v)", w.Code, w.Body.String(), err)
	}
}
