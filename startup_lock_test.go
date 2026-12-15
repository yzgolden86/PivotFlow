package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func TestStartupLockHelper(t *testing.T) {
	if os.Getenv("PIVOTFLOW_STARTUP_LOCK_TEST") != "1" {
		return
	}
	os.Args = []string{os.Args[0]}
	main()
}

func TestStartupRejectsOwnedDatabaseBeforeOpeningAnyStore(t *testing.T) {
	for _, owned := range []string{"primary", "billing", "outcome"} {
		t.Run(owned, func(t *testing.T) {
			directory := t.TempDir()
			paths := map[string]string{
				"primary": filepath.Join(directory, "primary.db"),
				"billing": filepath.Join(directory, "billing.db"),
				"outcome": filepath.Join(directory, "outcome.db"),
			}
			release, err := storage.AcquireInstanceLock(context.Background(), paths[owned])
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = release() }()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			binary := os.Getenv("PIVOTFLOW_MAINTENANCE_BINARY")
			var command *exec.Cmd
			if binary == "" {
				command = exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStartupLockHelper$")
			} else {
				command = exec.CommandContext(ctx, binary)
			}
			command.Dir = directory
			command.Env = append(os.Environ(),
				"PIVOTFLOW_STARTUP_LOCK_TEST=1",
				"SQLITE_PATH="+paths["primary"],
				"PIVOTFLOW_BILLING_JOURNAL_PATH="+paths["billing"],
				"PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH="+paths["outcome"],
				"PIVOTFLOW_MYSQL=", "PIVOTFLOW_POSTGRES=", "PIVOTFLOW_ENABLE_SQLITE_REPLICA=",
				"FUSION_MASTER_KEY=invalid-key-to-stop-unexpected-startup", "FUSION_MASTER_KEY_FILE=",
				"BIND_ADDRESS=127.0.0.1:0",
			)
			output, runErr := command.CombinedOutput()
			if runErr == nil || !strings.Contains(string(output), "实例数据库正在被其他服务或维护命令使用") || strings.Contains(string(output), "存储初始化失败") {
				t.Fatalf("startup did not refuse owned %s before store initialization: err=%v output=%s", owned, runErr, output)
			}
			for _, path := range paths {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("startup created or opened a database before acquiring every lease: %s err=%v", path, err)
				}
			}
		})
	}
}
