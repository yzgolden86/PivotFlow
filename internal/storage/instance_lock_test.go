package storage

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstanceLockExcludesMaintenanceAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "primary.db")
	release, err := AcquireInstanceLock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := AcquireInstanceLock(context.Background(), path); err == nil {
		_ = duplicate()
		t.Fatal("second process acquired the same database maintenance lease")
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	next, err := AcquireInstanceLock(context.Background(), path)
	if err != nil {
		t.Fatalf("released database remained locked: %v", err)
	}
	if err := next(); err != nil {
		t.Fatal(err)
	}
}

func TestInstanceLockRejectsNonPersistentPaths(t *testing.T) {
	for _, path := range []string{"", ":memory:", "file:temporary?mode=memory"} {
		if release, err := AcquireInstanceLock(context.Background(), path); err == nil {
			_ = release()
			t.Fatalf("nonpersistent lock path accepted: %q", path)
		}
	}
}

func TestInstanceLockRejectsHardLinks(t *testing.T) {
	for _, linkAfterLock := range []bool{false, true} {
		name := "existing aliases"
		if linkAfterLock {
			name = "alias created while locked"
		}
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			primary := filepath.Join(directory, "primary.db")
			alias := filepath.Join(directory, "alias.db")
			if err := os.WriteFile(primary, []byte("persistent database fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if linkAfterLock {
				release, err := AcquireInstanceLock(context.Background(), primary)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = release() }()
			}
			if err := os.Link(primary, alias); err != nil {
				t.Fatal(err)
			}
			primaryInfo, err := os.Stat(primary)
			if err != nil {
				t.Fatal(err)
			}
			aliasInfo, err := os.Stat(alias)
			if err != nil || !os.SameFile(primaryInfo, aliasInfo) {
				t.Fatalf("hard link identity: %v", err)
			}
			for _, path := range []string{primary, alias} {
				release, err := AcquireInstanceLock(context.Background(), path)
				if err == nil {
					_ = release()
					t.Errorf("acquired multiply linked primary %q", path)
				} else if !strings.Contains(err.Error(), "hard link") {
					t.Errorf("hard links were not explicitly rejected for %q: %v", path, err)
				}
			}
		})
	}
}

func TestInstanceLockCanonicalizesFileSymlink(t *testing.T) {
	directory := t.TempDir()
	primary := filepath.Join(directory, "primary.db")
	alias := filepath.Join(directory, "alias.db")
	if err := os.WriteFile(primary, []byte("persistent database fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(primary, alias); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("file symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	release, err := AcquireInstanceLock(context.Background(), alias)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := AcquireInstanceLock(context.Background(), primary); err == nil {
		_ = duplicate()
		t.Error("file symlink and target acquired separate locks")
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(alias + ".instance-lock.db"); !os.IsNotExist(err) {
		t.Errorf("file symlink produced its own lock sidecar: %v", err)
	}
	next, err := AcquireInstanceLock(context.Background(), primary)
	if err != nil {
		t.Fatal(err)
	}
	if err := next(); err != nil {
		t.Fatal(err)
	}
}

func TestInstanceLockCanonicalizesParentAlias(t *testing.T) {
	directory := t.TempDir()
	realParent := filepath.Join(directory, "real")
	aliasParent := filepath.Join(directory, "alias")
	if err := os.Mkdir(realParent, 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		command := exec.Command("powershell.exe", "-NonInteractive", "-Command", "New-Item -ItemType Junction -Path $env:PIVOTFLOW_LOCK_TEST_ALIAS -Target $env:PIVOTFLOW_LOCK_TEST_TARGET -ErrorAction Stop | Out-Null")
		command.Env = append(os.Environ(), "PIVOTFLOW_LOCK_TEST_ALIAS="+aliasParent, "PIVOTFLOW_LOCK_TEST_TARGET="+realParent)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("create directory junction: %v: %s", err, output)
		}
	} else if err := os.Symlink(realParent, aliasParent); err != nil {
		t.Fatal(err)
	}
	primary := filepath.Join(realParent, "not-yet-created.db")
	alias := filepath.Join(aliasParent, "not-yet-created.db")
	release, err := AcquireInstanceLock(context.Background(), alias)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := AcquireInstanceLock(context.Background(), primary); err == nil {
		_ = duplicate()
		t.Error("directory alias and target acquired separate locks")
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	next, err := AcquireInstanceLock(context.Background(), primary)
	if err != nil {
		t.Fatal(err)
	}
	if err := next(); err != nil {
		t.Fatal(err)
	}
}

func TestInstanceLockCrossProcess(t *testing.T) {
	if os.Getenv("PIVOTFLOW_INSTANCE_LOCK_CHILD") == "1" {
		release, err := AcquireInstanceLock(context.Background(), os.Getenv("PIVOTFLOW_INSTANCE_LOCK_PATH"))
		if err != nil {
			if os.Getenv("PIVOTFLOW_INSTANCE_LOCK_EXPECT") != "blocked" {
				t.Fatal(err)
			}
			return
		}
		defer func() { _ = release() }()
		if os.Getenv("PIVOTFLOW_INSTANCE_LOCK_EXPECT") == "blocked" {
			t.Fatal("child acquired the parent's instance lock")
		}
		return
	}
	primary := filepath.Join(t.TempDir(), "primary.db")
	release, err := AcquireInstanceLock(context.Background(), primary)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release() }()
	runChild := func(expect string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInstanceLockCrossProcess$", "-test.timeout=15s")
		command.Env = append(os.Environ(), "PIVOTFLOW_INSTANCE_LOCK_CHILD=1", "PIVOTFLOW_INSTANCE_LOCK_PATH="+primary, "PIVOTFLOW_INSTANCE_LOCK_EXPECT="+expect)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("cross process expect=%s: %v: %s", expect, err, output)
		}
	}
	runChild("blocked")
	if err := release(); err != nil {
		t.Fatal(err)
	}
	runChild("acquired")
}

func TestInstanceLocksReleaseAllAndRejectDuplicates(t *testing.T) {
	directory := t.TempDir()
	primary := filepath.Join(directory, "primary.db")
	billing := filepath.Join(directory, "billing.db")
	outcomes := filepath.Join(directory, "outcomes.db")
	release, err := AcquireInstanceLocks(context.Background(), primary, billing, outcomes)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{primary, billing, outcomes} {
		if duplicate, err := AcquireInstanceLock(context.Background(), path); err == nil {
			_ = duplicate()
			t.Errorf("group did not hold %q", path)
		}
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	next, err := AcquireInstanceLocks(context.Background(), outcomes, billing, primary)
	if err != nil {
		t.Fatal(err)
	}
	if err := next(); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][]string{nil, {primary, primary}, {primary, filepath.Join(directory, ".", "primary.db")}} {
		if duplicate, err := AcquireInstanceLocks(context.Background(), paths...); err == nil {
			_ = duplicate()
			t.Errorf("invalid lock group accepted: %v", paths)
		}
	}
	if err := os.WriteFile(primary, []byte("persistent database fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(directory, "alias.db")
	if err := os.Link(primary, alias); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := AcquireInstanceLocks(context.Background(), primary, alias); err == nil {
		_ = duplicate()
		t.Fatal("same source hard link accepted as independent lock group")
	}
}

func TestInstanceLocksFailureReleasesEarlierLocksInCanonicalOrder(t *testing.T) {
	directory := t.TempDir()
	first := filepath.Join(directory, "a-first.db")
	blocked := filepath.Join(directory, "z-blocked.db")
	releaseBlocked, err := AcquireInstanceLock(context.Background(), blocked)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = releaseBlocked() }()
	if release, err := AcquireInstanceLocks(context.Background(), blocked, first); err == nil {
		_ = release()
		t.Fatal("group accepted a held member")
	}
	if _, err := os.Stat(first + ".instance-lock.db"); err != nil {
		t.Fatalf("group did not acquire in canonical order before encountering held member: %v", err)
	}
	releaseFirst, err := AcquireInstanceLock(context.Background(), first)
	if err != nil {
		t.Fatalf("failed group leaked earlier lock: %v", err)
	}
	if err := releaseFirst(); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := AcquireInstanceLock(context.Background(), blocked); err == nil {
		_ = duplicate()
		t.Fatal("failed group released another owner's lock")
	}
}
