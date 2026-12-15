package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

func canonicalInstanceLockPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" || path == ":memory:" || strings.HasPrefix(strings.ToLower(path), "file:") {
		return "", errors.New("instance lock requires a persistent database file path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return "", fmt.Errorf("create instance lock directory: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if errors.Is(err, os.ErrNotExist) {
		parent, parentErr := filepath.EvalSymlinks(filepath.Dir(absolute))
		if parentErr != nil {
			return "", fmt.Errorf("resolve instance lock parent: %w", parentErr)
		}
		canonical = filepath.Join(parent, filepath.Base(absolute))
	} else if err != nil {
		return "", fmt.Errorf("resolve instance lock database: %w", err)
	}
	absolute, err = filepath.Abs(canonical)
	if err != nil {
		return "", err
	}
	if err := validateInstanceLockIdentity(absolute); err != nil {
		return "", err
	}
	return absolute, nil
}

func AcquireInstanceLocks(ctx context.Context, paths ...string) (func() error, error) {
	if len(paths) == 0 {
		return nil, errors.New("instance lock group requires at least one database path")
	}
	canonicalPaths := make([]string, 0, len(paths))
	identities := make([]os.FileInfo, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		canonical, err := canonicalInstanceLockPath(path)
		if err != nil {
			return nil, err
		}
		key := instanceLockPathKey(canonical)
		if seen[key] {
			return nil, errors.New("instance lock group requires distinct database sources")
		}
		info, err := os.Stat(canonical)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if info != nil {
			for _, previous := range identities {
				if os.SameFile(info, previous) {
					return nil, errors.New("instance lock group requires distinct database sources")
				}
			}
			identities = append(identities, info)
		}
		seen[key] = true
		canonicalPaths = append(canonicalPaths, canonical)
	}
	sort.Slice(canonicalPaths, func(first, second int) bool {
		return instanceLockPathKey(canonicalPaths[first]) < instanceLockPathKey(canonicalPaths[second])
	})
	releases := make([]func() error, 0, len(canonicalPaths))
	var once sync.Once
	var releaseErr error
	releaseAll := func() error {
		once.Do(func() {
			for index := len(releases) - 1; index >= 0; index-- {
				releaseErr = errors.Join(releaseErr, releases[index]())
			}
		})
		return releaseErr
	}
	for _, path := range canonicalPaths {
		release, err := AcquireInstanceLock(ctx, path)
		if err != nil {
			return nil, errors.Join(err, releaseAll())
		}
		releases = append(releases, release)
	}
	return releaseAll, nil
}

func instanceLockPathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func AcquireInstanceLock(ctx context.Context, path string) (func() error, error) {
	absolute, err := canonicalInstanceLockPath(path)
	if err != nil {
		return nil, err
	}
	uriPath := filepath.ToSlash(absolute + ".instance-lock.db")
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	lockURL := url.URL{Scheme: "file", Path: uriPath}
	parameters := url.Values{}
	parameters.Add("_pragma", "busy_timeout(0)")
	lockURL.RawQuery = parameters.Encode()
	database, err := sql.Open("sqlite", lockURL.String())
	if err != nil {
		return nil, err
	}
	database.SetMaxOpenConns(1)
	if _, err := database.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS instance_guard (singleton INTEGER PRIMARY KEY CHECK(singleton=1))"); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("database is already owned by a running instance or maintenance process: %w", err)
	}
	connection, err := database.Conn(ctx)
	if err != nil {
		_ = database.Close()
		return nil, err
	}
	if _, err := connection.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		_ = connection.Close()
		_ = database.Close()
		return nil, fmt.Errorf("database is already owned by a running instance or maintenance process: %w", err)
	}
	if err := validateInstanceLockIdentity(absolute); err != nil {
		_, _ = connection.ExecContext(context.Background(), "ROLLBACK")
		_ = connection.Close()
		_ = database.Close()
		return nil, err
	}
	var once sync.Once
	var releaseErr error
	return func() error {
		once.Do(func() {
			_, rollbackErr := connection.ExecContext(context.Background(), "ROLLBACK")
			releaseErr = errors.Join(rollbackErr, connection.Close(), database.Close())
		})
		return releaseErr
	}, nil
}

func validateInstanceLockIdentity(path string) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect instance database identity: %w", err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("inspect instance database identity: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("instance lock requires a regular database file")
	}
	links, err := instanceDatabaseLinkCount(file)
	if err != nil {
		return fmt.Errorf("inspect instance database hard links: %w", err)
	}
	if links != 1 {
		return errors.New("instance database must have exactly one hard link; aliases can select different SQLite WAL and lock files")
	}
	return nil
}
