package diskusage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ypanel/shared/dto"
)

func TestTreeProgressCacheAndCancellation(t *testing.T) {
	path := t.TempDir()
	if err := os.Mkdir(filepath.Join(path, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := TreeWithProgress(ctx, path, false, func(p dto.ToolProgress) {
		if p.Phase == "usage" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scan cancellation: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "child", "data"), []byte("123"), 0o600); err != nil {
		t.Fatal(err)
	}
	var updates []dto.ToolProgress
	record := func(p dto.ToolProgress) { updates = append(updates, p) }
	result, err := TreeWithProgress(t.Context(), path, false, record)
	if err != nil || result.Total != 3 || len(updates) != 3 || updates[0].Phase != "directory" ||
		updates[1].Phase != "usage" || updates[1].Total != 1 || updates[2].Completed != 1 {
		t.Fatalf("uncached scan: %+v, %+v, %v", result, updates, err)
	}
	updates = nil
	cached, err := TreeWithProgress(t.Context(), path, false, record)
	if err != nil || !cached.CollectedAt.Equal(result.CollectedAt) || len(updates) != 1 || updates[0].Phase != "cached" {
		t.Fatalf("cached scan: %+v, %+v, %v", cached, updates, err)
	}
}
