package service

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ypanel/core/internal/db"
)

// The optional fixture has schema ypanel_fixture.items and the yp_native and
// yp_sha2 users configured with the corresponding MySQL authentication plugins.
func TestMySQLAuthenticationPlugins(t *testing.T) {
	addr := os.Getenv("YPANEL_MYSQL_TEST_ADDRESS")
	password := os.Getenv("YPANEL_MYSQL_TEST_PASSWORD")
	if addr == "" || password == "" {
		t.Skip("set YPANEL_MYSQL_TEST_ADDRESS and YPANEL_MYSQL_TEST_PASSWORD for the isolated MySQL fixture")
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	gdb, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	svc := NewDatabaseService(gdb, nil, nil, "test-only")
	admin := NewDBAdminService(gdb, svc)
	for _, user := range []string{"yp_native", "yp_sha2"} {
		t.Run(user, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			name := strings.ReplaceAll(user, "_", "-")
			row, err := svc.AddExternalInstance(ctx, name, "mysql", host, port, user, password, "", false)
			if err != nil {
				t.Fatal(err)
			}
			tables, err := admin.Tables(ctx, row.ID, "ypanel_fixture", "")
			if err != nil || len(tables) != 1 || tables[0].Name != "items" {
				t.Fatalf("table browser: %+v, %v", tables, err)
			}
			if _, err := svc.AddExternalInstance(ctx, name+"-bad", "mysql", host, port, user, password+"-invalid", "", false); err == nil {
				t.Fatal("incorrect password was accepted")
			}
		})
	}
}
