// Tests for SQLite persistence and encrypted credential storage.
package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testMasterKey = "test-master-key-with-at-least-32-bytes"

func TestTargetStorePersistsMachinesAndDoesNotPreloadMachines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soomcast.db")
	store, err := openTargetStore(path, testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if store != nil {
			if err := store.close(); err != nil {
				t.Errorf("close store: %v", err)
			}
		}
	})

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

	targets, err := store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 0 {
		t.Fatalf("new database contains %d machines, want 0", len(targets))
	}

	want := []Target{
		{Name: "test-server-one", Addr: "192.0.2.1:22", User: "test-user", Password: "test-password", KeyPath: "/tmp/test-key"},
		{Name: "test-server-two", Addr: "192.0.2.2:22", User: "test-user", Password: "another-test-password"},
	}
	for i := range want {
		added, err := store.addTarget(want[i])
		if err != nil {
			t.Fatal(err)
		}
		want[i].ID = added.ID
	}

	if err := store.close(); err != nil {
		t.Fatal(err)
	}
	store = nil
	store, err = openTargetStore(path, testMasterKey)
	if err != nil {
		t.Fatal(err)
	}

	targets, err = store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != len(want) {
		t.Fatalf("persisted machine count = %d, want %d", len(targets), len(want))
	}
	for i := range want {
		if targets[i] != want[i] {
			t.Errorf("persisted target = %#v, want %#v", targets[i], want[i])
		}
	}

	for _, target := range targets {
		if err := store.deleteTarget(target.ID); err != nil {
			t.Fatal(err)
		}
	}
	targets, err = store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 0 {
		t.Fatalf("machine count after deleting all = %d, want 0", len(targets))
	}
}

func TestTargetStoreEncryptsPasswordsAtRest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soomcast.db")
	store, err := openTargetStore(path, testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})

	const password = "test-password-that-must-not-be-plaintext"
	if _, err := store.addTarget(Target{
		Name: "test-server", Addr: "192.0.2.3:22", User: "test-user", Password: password,
	}); err != nil {
		t.Fatal(err)
	}

	var storedPassword string
	if err := store.db.QueryRow("SELECT password FROM machines").Scan(&storedPassword); err != nil {
		t.Fatal(err)
	}
	if storedPassword == password || !strings.HasPrefix(storedPassword, passwordEnvelopePrefix) {
		t.Fatalf("database password = %q, want encrypted envelope", storedPassword)
	}
	databaseBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(databaseBytes, []byte(password)) {
		t.Fatal("database file contains the plaintext password")
	}

	targets, err := store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Password != password {
		t.Fatalf("decrypted targets = %#v, want password restored", targets)
	}
}

func TestTargetStoreRejectsMissingOrIncorrectMasterKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soomcast.db")
	store, err := openTargetStore(path, testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.addTarget(Target{
		Name: "test-server", Addr: "192.0.2.4:22", User: "test-user", Password: "test-password",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.close(); err != nil {
		t.Fatal(err)
	}

	withoutKey, err := openTargetStore(path, "")
	if err != nil {
		t.Fatal(err)
	}
	targets, err := withoutKey.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Password != "" {
		t.Fatalf("targets without key = %#v, want password unavailable", targets)
	}
	if _, err := withoutKey.addTarget(Target{
		Name: "another-server", Addr: "192.0.2.5:22", User: "test-user", Password: "must-not-save",
	}); err == nil {
		t.Fatal("adding a password without a master key succeeded")
	}
	if err := withoutKey.close(); err != nil {
		t.Fatal(err)
	}

	wrongKey, err := openTargetStore(path, strings.Repeat("x", 40))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := wrongKey.close(); err != nil {
			t.Errorf("close wrong-key store: %v", err)
		}
	}()
	if _, err := wrongKey.listTargets(); err == nil {
		t.Fatal("listing with an incorrect master key succeeded")
	}
}

func TestTargetStoreMigratesLegacyPlaintextPasswords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soomcast.db")
	createLegacyDatabase(t, path, "legacy-test-password")

	store, err := openTargetStore(path, testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()

	targets, err := store.listTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Password != "legacy-test-password" {
		t.Fatalf("migrated targets = %#v, want legacy password restored", targets)
	}
	var storedPassword string
	if err := store.db.QueryRow("SELECT password FROM machines").Scan(&storedPassword); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(storedPassword, passwordEnvelopePrefix) {
		t.Fatalf("migrated database password = %q, want encrypted envelope", storedPassword)
	}
	databaseBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(databaseBytes, []byte("legacy-test-password")) {
		t.Fatal("migrated database file still contains the legacy plaintext password")
	}
}

func TestTargetStoreRefusesPlaintextMigrationWithoutMasterKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soomcast.db")
	createLegacyDatabase(t, path, "legacy-test-password")

	if _, err := openTargetStore(path, ""); err == nil || !strings.Contains(err.Error(), "SOOMCAST_MASTER_KEY") {
		t.Fatalf("openTargetStore without key error = %v, want master-key guidance", err)
	}
}

func TestPasswordEncryptionRejectsTamperingAndInvalidKeys(t *testing.T) {
	key, err := deriveMasterKey(testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := encryptPassword("test-password", key)
	if err != nil {
		t.Fatal(err)
	}
	tampered := encrypted[:len(encrypted)-1] + "A"
	if _, err := decryptPassword(tampered, key); err == nil {
		t.Fatal("decryptPassword accepted a modified ciphertext")
	}
	if _, err := encryptPassword("test-password", nil); err == nil {
		t.Fatal("encryptPassword accepted a missing key")
	}
	if _, err := deriveMasterKey("short"); err == nil {
		t.Fatal("deriveMasterKey accepted a short master key")
	}
}

func createLegacyDatabase(t *testing.T, path, password string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("close legacy database: %v", err)
		}
	}()
	if _, err := db.Exec(`
		CREATE TABLE machines (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			address TEXT NOT NULL,
			username TEXT NOT NULL,
			password TEXT NOT NULL DEFAULT ''
		)
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		"INSERT INTO machines (name, address, username, password) VALUES (?, ?, ?, ?)",
		"legacy", "192.0.2.10:22", "legacy-user", password,
	); err != nil {
		t.Fatal(err)
	}
}
