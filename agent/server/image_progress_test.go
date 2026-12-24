package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ypanel/agent/internal/dockerx"
	"github.com/ypanel/shared/dto"
)

func TestImagePullWithProgressAndLegacyEnvelope(t *testing.T) {
	var requests atomic.Int32
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ping" {
			w.Header().Set("API-Version", "1.52")
			w.WriteHeader(http.StatusOK)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/images/create") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch requests.Add(1) {
		case 1, 2:
			_, _ = w.Write([]byte("{\"status\":\"Downloading\",\"id\":\"layer\",\"progress\":\"5 MB / 10 MB\"}\n"))
			_, _ = w.Write([]byte("{\"status\":\"Status: image is up to date\"}\n"))
		case 3:
			_, _ = w.Write([]byte("{\"status\":\"Downloading\",\"id\":\"layer\",\"progress\":\"5 MB / 10 MB\"}\n{\"status\":"))
		}
	}))
	defer engine.Close()
	t.Setenv("DOCKER_HOST", "tcp://"+strings.TrimPrefix(engine.URL, "http://"))
	s := &Server{dock: dockerx.New()}
	for _, tc := range []struct {
		query, mime string
		fail        bool
	}{
		{"?progress=1", "application/x-ndjson", false},
		{"", "application/json; charset=utf-8", false},
		{"?progress=1", "application/x-ndjson", true},
	} {
		req := httptest.NewRequest(http.MethodPost, "/agent/v1/docker/images/pull"+tc.query, strings.NewReader(`{"ref":"fixture:tag"}`))
		out := httptest.NewRecorder()
		s.handleDockerImagePull(out, req)
		if got := out.Result().Header.Get("Content-Type"); got != tc.mime {
			t.Fatalf("content type: %q", got)
		}
		dec := json.NewDecoder(out.Body)
		if tc.query != "" {
			var event struct {
				Progress dto.ToolProgress `json:"progress"`
			}
			if err := dec.Decode(&event); err != nil || event.Progress.Phase != "pull" || !strings.Contains(event.Progress.Detail, "5 MB / 10 MB") {
				t.Fatalf("progress: %+v, %v", event, err)
			}
			if !out.Flushed {
				t.Fatal("progress was not flushed")
			}
		}
		var final dto.Resp[map[string]string]
		if err := dec.Decode(&final); err != nil || (final.Code != 0) != tc.fail {
			t.Fatalf("final result: %+v, %v", final, err)
		}
	}
	if requests.Load() != 3 {
		t.Fatalf("image requests: %d", requests.Load())
	}
}
