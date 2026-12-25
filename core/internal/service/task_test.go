package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ypanel/core/internal/model"
)

func TestTaskServiceCancel(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "task.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sql.Close() })
	if err := db.AutoMigrate(&model.AppTask{}); err != nil {
		t.Fatal(err)
	}

	service := NewTaskService(db)
	started := make(chan struct{})
	task, err := service.StartTask("test", "可取消任务", "", 0, func(ctx context.Context, _ TaskLogf) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started

	if err := service.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := service.Get(task.ID)
		if getErr == nil && current.Status == TaskCanceled {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	current, err := service.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Fatalf("expected canceled task, got %s", current.Status)
}
