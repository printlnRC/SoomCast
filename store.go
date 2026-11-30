package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const databasePath = "data/soomcast.db"

type targetStore struct {
	db *sql.DB
}

func openTargetStore(path string) (*targetStore, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("création du dossier de base de données: %w", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, fmt.Errorf("protection du dossier de base de données: %w", err)
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("création de la base de données: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("fermeture du fichier de base de données: %w", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		return nil, fmt.Errorf("protection du fichier de base de données: %w", err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("ouverture de la base de données: %w", err)
	}
	db.SetMaxOpenConns(1)

	store := &targetStore{db: db}
	if err := store.initialize(); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			return nil, errors.Join(err, fmt.Errorf("fermeture de la base de données: %w", closeErr))
		}
		return nil, err
	}
	return store, nil
}

func (store *targetStore) initialize() error {
	if _, err := store.db.Exec(`
		CREATE TABLE IF NOT EXISTS machines (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			address TEXT NOT NULL,
			username TEXT NOT NULL,
			password TEXT NOT NULL DEFAULT ''
		)
	`); err != nil {
		return fmt.Errorf("création de la table des machines: %w", err)
	}
	return nil
}

func (store *targetStore) listTargets() ([]Target, error) {
	rows, err := store.db.Query("SELECT id, name, address, username, password FROM machines ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("lecture des machines: %w", err)
	}
	defer rows.Close()

	targets := make([]Target, 0)
	for rows.Next() {
		var target Target
		if err := rows.Scan(&target.ID, &target.Name, &target.Addr, &target.User, &target.Password); err != nil {
			return nil, fmt.Errorf("lecture d'une machine: %w", err)
		}
		targets = append(targets, target)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("parcours des machines: %w", err)
	}
	return targets, nil
}

func (store *targetStore) addTarget(target Target) (Target, error) {
	result, err := store.db.Exec(
		"INSERT INTO machines (name, address, username, password) VALUES (?, ?, ?, ?)",
		target.Name, target.Addr, target.User, target.Password,
	)
	if err != nil {
		return Target{}, fmt.Errorf("enregistrement de la machine %q: %w", target.Name, err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Target{}, fmt.Errorf("lecture de l'identifiant de la machine %q: %w", target.Name, err)
	}
	target.ID = uint64(id)
	return target, nil
}

func (store *targetStore) persistFallbackPassword(password string) error {
	if password == "" {
		return nil
	}
	if _, err := store.db.Exec("UPDATE machines SET password = ? WHERE password = ''", password); err != nil {
		return fmt.Errorf("enregistrement du mot de passe de repli: %w", err)
	}
	return nil
}

func (store *targetStore) deleteTarget(id uint64) error {
	result, err := store.db.Exec("DELETE FROM machines WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("suppression de la machine: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("vérification de la suppression: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("machine introuvable (id %d)", id)
	}
	return nil
}

func (store *targetStore) close() error {
	if err := store.db.Close(); err != nil {
		return fmt.Errorf("fermeture de la base de données: %w", err)
	}
	return nil
}
