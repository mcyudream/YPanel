package agentclient

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/ypanel/shared/dto"
)

func TestGetWithProgressCompatibilityAndTerminalEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		phases     []string
		fail       bool
	}{
		{"legacy", `{"code":0,"data":{"total":25}}`, nil, false},
		{"stream", `{"progress":{"phase":"directory"}}
{"progress":{"phase":"usage","completed":3,"total":3}}
{"code":0,"data":{"total":25}}`, []string{"directory", "usage"}, false},
		{"partial", `{"progress":{"phase":"directory"}}`, []string{"directory"}, true},
		{"agent error", `{"progress":{"phase":"directory"}}
{"code":1,"message":"error fixture","data":null}`, []string{"directory"}, true},
		{"no envelope", `{"data":{"total":25}}`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintln(w, tc.body)
			}))
			defer server.Close()
			var phases []string
			result, err := GetWithProgress[dto.DiskUsageTree](New(server.URL, "fixture"), t.Context(), "/fixture?progress=1", func(p dto.ToolProgress) {
				phases = append(phases, p.Phase)
			})
			if !reflect.DeepEqual(phases, tc.phases) || (err != nil) != tc.fail || (!tc.fail && (result == nil || result.Total != 25)) {
				t.Fatalf("progress: %v, result: %+v, error: %v", phases, result, err)
			}
		})
	}
}
