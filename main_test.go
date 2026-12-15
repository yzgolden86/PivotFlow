package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestContainerListenerAcceptsPublishedPort(t *testing.T) {
	t.Setenv("BIND_ADDRESS", "")
	t.Setenv("PORT", "8080")
	t.Setenv("PIVOTFLOW_CONTAINER", "1")
	if address := listenAddress(); address != "0.0.0.0:8080" {
		t.Fatalf("container listener=%q, want 0.0.0.0:8080", address)
	}
	t.Setenv("PORT", "9090")
	if address := listenAddress(); address != "0.0.0.0:9090" {
		t.Fatalf("container listener=%q, want 0.0.0.0:9090", address)
	}
	t.Setenv("BIND_ADDRESS", "127.0.0.1:9091")
	if address := listenAddress(); address != "127.0.0.1:9091" {
		t.Fatalf("explicit container listener=%q", address)
	}
}

func TestUnknownStartupArgumentHelper(t *testing.T) {
	argument := os.Getenv("PIVOTFLOW_STARTUP_ARGUMENT_TEST")
	if argument == "" {
		return
	}
	os.Args = []string{"pivotflow", argument}
	main()
}

func TestUnknownStartupArgumentsNeverOpenDatabase(t *testing.T) {
	for _, argument := range []string{"-check", "check", "--unknown"} {
		t.Run(argument, func(t *testing.T) {
			directory := t.TempDir()
			blocker := filepath.Join(directory, "blocked")
			if err := os.WriteFile(blocker, []byte("no database may be opened"), 0600); err != nil {
				t.Fatal(err)
			}
			command := exec.Command(os.Args[0], "-test.run=^TestUnknownStartupArgumentHelper$")
			command.Dir = directory
			for _, variable := range os.Environ() {
				name, _, _ := strings.Cut(variable, "=")
				if strings.EqualFold(name, "SQLITE_PATH") || strings.EqualFold(name, "PIVOTFLOW_MYSQL") || strings.EqualFold(name, "PIVOTFLOW_POSTGRES") || strings.EqualFold(name, "PIVOTFLOW_STARTUP_ARGUMENT_TEST") {
					continue
				}
				command.Env = append(command.Env, variable)
			}
			command.Env = append(command.Env, "PIVOTFLOW_STARTUP_ARGUMENT_TEST="+argument, "SQLITE_PATH="+filepath.Join(blocker, "not-opened.db"))
			output, err := command.CombinedOutput()
			if err == nil || !strings.Contains(string(output), "维护命令参数无效") || strings.Contains(string(output), "存储初始化失败") {
				t.Fatalf("argument=%q err=%v output=%s", argument, err, output)
			}
		})
	}
}

func TestListenAddressDefaultsToLoopback(t *testing.T) {
	t.Setenv("BIND_ADDRESS", "")
	if address := listenAddress(); address != "127.0.0.1:8080" {
		t.Fatalf("listen address=%q, want 127.0.0.1:8080", address)
	}
}

func TestListenAddressHonorsExplicitHost(t *testing.T) {
	t.Setenv("BIND_ADDRESS", "10.0.0.5:9090")
	if address := listenAddress(); address != "10.0.0.5:9090" {
		t.Fatalf("listen address=%q, want explicit 10.0.0.5:9090", address)
	}
}

func TestListenAddressPreservesLegacyPortOnlySetting(t *testing.T) {
	t.Setenv("BIND_ADDRESS", "")
	t.Setenv("PORT", "8089")
	if address := listenAddress(); address != "127.0.0.1:8089" {
		t.Fatalf("listen address=%q, want 127.0.0.1:8089", address)
	}
}

func TestTrustedProxiesNoneOmitsAllForwardedHeaders(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "none")
	if proxies := getTrustedProxies(); proxies != nil {
		t.Fatalf("trusted proxies=%v, want none", proxies)
	}
}

func TestTrustedProxiesRejectsBroadWildcard(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "0.0.0.0/0")
	if proxies := getTrustedProxies(); proxies != nil {
		t.Fatalf("broad proxy CIDR accepted: %v", proxies)
	}
}

func TestTrustedProxiesAcceptsExplicitCIDR(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", " 127.0.0.1/32, 10.0.0.0/8 ")
	proxies := getTrustedProxies()
	if len(proxies) != 2 || proxies[0] != "127.0.0.1/32" || proxies[1] != "10.0.0.0/8" {
		t.Fatalf("trusted proxies=%v, want explicit CIDRs", proxies)
	}
}

func TestMaintenanceCommandRejectsUnknownMode(t *testing.T) {
	command, err := parseMaintenanceCommand([]string{"--migrate-only"})
	if err != nil || command.Mode != maintenanceMigrate {
		t.Fatalf("command=%+v err=%v", command, err)
	}
	if _, err := parseMaintenanceCommand([]string{"--unknown"}); err == nil {
		t.Fatal("unknown maintenance flag was accepted")
	}
}

func TestMaintenanceCommandNeverStartsExternalTasks(t *testing.T) {
	for _, mode := range []maintenanceMode{maintenanceCheck, maintenanceMigrate, maintenanceRestoreVerify} {
		flags := maintenanceFlags{Mode: mode, BillingBatchSize: 25}
		plan := buildMaintenancePlan(flags)
		if plan.StartHTTP || plan.StartScheduler || plan.StartWebhooks || plan.StartWebDAV || plan.StartUpstream {
			t.Fatalf("mode %s would start external work: %+v", mode, plan)
		}
		if plan.RunMigrations != (mode == maintenanceMigrate) || plan.OpenStore != (mode != maintenanceRestoreVerify) {
			t.Fatalf("mode %s planned incompatible local store work: %+v", mode, plan)
		}
		if mode == maintenanceMigrate && (plan.BillingBatchSize != 25 || !plan.AllowPartialContinue) {
			t.Fatalf("migration mode lost bounded resume behavior: %+v", plan)
		}
	}
}

func TestMaintenanceCommandReportsActionableFailureSteps(t *testing.T) {
	steps := maintenanceFailureSteps(map[string]error{
		"open primary store":      errors.New("permission denied"),
		"verify schema":           errors.New("incompatible schema"),
		"open billing journal":    errors.New("wrong key"),
		"recover pending charges": errors.New("journal checksum mismatch"),
	})
	joined := strings.Join(steps, " | ")
	if len(steps) != 5 || !strings.Contains(joined, "open primary store") || !strings.Contains(joined, "journal checksum mismatch") {
		t.Fatalf("failure steps=%v", steps)
	}
	if !strings.Contains(joined, "open billing journal") || !strings.Contains(steps[len(steps)-1], "do not start normal") {
		t.Fatalf("key failure did not state the stop boundary: %v", steps)
	}
}
