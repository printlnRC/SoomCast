package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTargetStorePersistsMachinesAndDoesNotPreloadMachines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "soomcast.db")
	store, err := openTargetStore(path)
	if err != nil {
		t.Fatal(err)
	}
	dbInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := dbInfo.Mode().Perm(); got != 0600 {
		t.Errorf("database permissions = %04o, want 0600", got)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0700 {
		t.Errorf("database directory permissions = %04o, want 0700", got)
	}
	t.Cleanup(func() {
		if store != nil {
			if err := store.close(); err != nil {
				t.Errorf("close store: %v", err)
			}
		}
	})

	targets, err := store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 0 {
		t.Fatalf("new database contains %d machines, want 0", len(targets))
	}

	addedTargets := make([]Target, 0, 2)
	for _, target := range []Target{
		{Name: "test-server-one", Addr: "192.0.2.1:22", User: "test-user", Password: "test-password"},
		{Name: "test-server-two", Addr: "192.0.2.2:22", User: "test-user", Password: "another-test-password"},
	} {
		added, err := store.addTarget(target)
		if err != nil {
			t.Fatal(err)
		}
		addedTargets = append(addedTargets, added)
	}
	if err := store.close(); err != nil {
		t.Fatal(err)
	}
	store = nil

	store, err = openTargetStore(path)
	if err != nil {
		t.Fatal(err)
	}
	targets, err = store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != len(addedTargets) {
		t.Fatalf("persisted machine count = %d, want %d", len(targets), len(addedTargets))
	}
	for i := range addedTargets {
		if targets[i] != addedTargets[i] {
			t.Fatalf("persisted target = %#v, want %#v", targets[i], addedTargets[i])
		}
	}

	for _, target := range targets {
		if err := store.deleteTarget(target.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.close(); err != nil {
		t.Fatal(err)
	}
	store = nil

	store, err = openTargetStore(path)
	if err != nil {
		t.Fatal(err)
	}
	targets, err = store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 0 {
		t.Fatalf("machine count after deleting all and reopening = %d, want 0", len(targets))
	}
}

func TestTargetStorePersistsFallbackPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "soomcast.db")
	store, err := openTargetStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})

	target, err := store.addTarget(Target{
		Name: "test-server", Addr: "192.0.2.3:22", User: "test-user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.persistFallbackPassword("test-shared-password"); err != nil {
		t.Fatal(err)
	}
	targets, err := store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	target.Password = "test-shared-password"
	if len(targets) != 1 || targets[0] != target {
		t.Fatalf("persisted fallback password in targets = %#v", targets)
	}
}
