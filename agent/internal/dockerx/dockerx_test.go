package dockerx

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/moby/moby/client"
)

func TestListComposeUsesComposeLabelFilter(t *testing.T) {
	for _, tc := range []struct {
		name, project, label string
	}{
		{name: "全部编排", label: LabelComposeProject},
		{name: "指定项目", project: "demo", label: LabelComposeProject + "=demo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/containers/json") {
					http.NotFound(w, r)
					return
				}
				query := r.URL.Query()
				if query.Get("all") != "1" {
					t.Error("Compose 查询应包含已停止的容器")
				}
				var filters map[string]map[string]bool
				if err := json.Unmarshal([]byte(query.Get("filters")), &filters); err != nil {
					t.Errorf("Docker filters 参数错误: %v", err)
				} else if len(filters) != 1 || len(filters["label"]) != 1 || !filters["label"][tc.label] {
					t.Errorf("Compose 标签过滤 = %v，期望 %q", filters, tc.label)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `[{"Names":["/demo-web"],"Image":"nginx:1","State":"exited","Labels":{"com.docker.compose.project":"demo"}}]`)
			}))
			t.Cleanup(server.Close)
			cli, err := client.NewClientWithOpts(client.WithHost(server.URL), client.WithVersion("1.44"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = cli.Close() })
			var manager Manager
			manager.once.cli = cli
			items, err := manager.ListCompose(t.Context(), tc.project)
			if err != nil {
				t.Fatal(err)
			}
			if len(items) != 1 || items[0].Name != "demo-web" || items[0].Image != "nginx:1" || items[0].State != "exited" || items[0].Labels[LabelComposeProject] != "demo" {
				t.Fatalf("Compose 容器摘要错误: %+v", items)
			}
		})
	}
}
