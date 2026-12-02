// SQLite persistence and credential encryption for SoomCast machine targets.
package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"
	_ "modernc.org/sqlite"
)

const (
	databasePath              = "data/soomcast.db"
	passwordEnvelopePrefix    = "enc:v1:"
	passwordEncryptionContext = "soomcast/machines/password/v1"
	masterKeyDerivationSalt   = "com.soomcast.desktop/password-encryption/v1"
)

type targetStore struct {
	db            *sql.DB
	encryptionKey []byte
}

func openTargetStore(path, masterKey string) (*targetStore, error) {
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

	encryptionKey, err := deriveMasterKey(masterKey)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("ouverture de la base de données: %w", err)
	}
	db.SetMaxOpenConns(1)

	store := &targetStore{db: db, encryptionKey: encryptionKey}
	if err := store.prepareDatabase(); err != nil {
		return nil, closeStoreAfterError(store, err)
	}
	if err := store.initialize(); err != nil {
		return nil, closeStoreAfterError(store, err)
	}
	if err := store.migratePlaintextPasswords(); err != nil {
		return nil, closeStoreAfterError(store, err)
	}
	return store, nil
}

func closeStoreAfterError(store *targetStore, cause error) error {
	if err := store.close(); err != nil {
		return errors.Join(cause, fmt.Errorf("fermeture de la base de données: %w", err))
	}
	return cause
}

func deriveMasterKey(masterKey string) ([]byte, error) {
	if masterKey == "" {
		return nil, nil
	}
	if len(masterKey) < 32 {
		return nil, fmt.Errorf("SOOMCAST_MASTER_KEY doit contenir au moins 32 octets")
	}
	return argon2.IDKey(
		[]byte(masterKey),
		[]byte(masterKeyDerivationSalt),
		3,
		64*1024,
		2,
		32,
	), nil
}

func (store *targetStore) prepareDatabase() error {
	var journalMode string
	if err := store.db.QueryRow("PRAGMA journal_mode=DELETE").Scan(&journalMode); err != nil {
		return fmt.Errorf("configuration du journal SQLite: %w", err)
	}
	if !strings.EqualFold(journalMode, "delete") {
		return fmt.Errorf("mode de journal SQLite inattendu: %s", journalMode)
	}
	if _, err := store.db.Exec("PRAGMA secure_delete=ON"); err != nil {
		return fmt.Errorf("activation de l'effacement sécurisé SQLite: %w", err)
	}
	return nil
}

func (store *targetStore) initialize() error {
	if _, err := store.db.Exec(`
		CREATE TABLE IF NOT EXISTS machines (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			address TEXT NOT NULL,
			username TEXT NOT NULL,
			password TEXT NOT NULL DEFAULT '',
			key_path TEXT NOT NULL DEFAULT ''
		)
	`); err != nil {
		return fmt.Errorf("création de la table des machines: %w", err)
	}

	hasKeyPath, err := store.hasColumn("key_path")
	if err != nil {
		return err
	}
	if !hasKeyPath {
		if _, err := store.db.Exec("ALTER TABLE machines ADD COLUMN key_path TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("ajout de la colonne de clé SSH: %w", err)
		}
	}
	return nil
}

func (store *targetStore) hasColumn(wanted string) (bool, error) {
	rows, err := store.db.Query("PRAGMA table_info(machines)")
	if err != nil {
		return false, fmt.Errorf("lecture du schéma des machines: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid          int
			name         string
			columnType   string
			notNull      int
			defaultValue sql.NullString
			primaryKey   int
		)
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, fmt.Errorf("lecture d'une colonne des machines: %w", err)
		}
		if name == wanted {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("parcours du schéma des machines: %w", err)
	}
	return false, nil
}

func (store *targetStore) migratePlaintextPasswords() error {
	tx, err := store.db.Begin()
	if err != nil {
		return fmt.Errorf("démarrage de la migration des mots de passe: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.Query("SELECT id, password FROM machines")
	if err != nil {
		return fmt.Errorf("lecture des mots de passe à migrer: %w", err)
	}
	type passwordRecord struct {
		id       int64
		password string
	}
	var legacyRecords []passwordRecord
	for rows.Next() {
		var record passwordRecord
		if err := rows.Scan(&record.id, &record.password); err != nil {
			rows.Close()
			return fmt.Errorf("lecture d'un mot de passe à migrer: %w", err)
		}
		if record.password != "" && !strings.HasPrefix(record.password, passwordEnvelopePrefix) {
			legacyRecords = append(legacyRecords, record)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("parcours des mots de passe à migrer: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("fermeture des mots de passe à migrer: %w", err)
	}

	if len(legacyRecords) > 0 && len(store.encryptionKey) == 0 {
		return fmt.Errorf("la base contient des mots de passe en clair et SOOMCAST_MASTER_KEY est absente ou vide dans l'environnement du processus; exportez-la pour les migrer")
	}
	for _, record := range legacyRecords {
		encrypted, err := encryptPassword(record.password, store.encryptionKey)
		if err != nil {
			return fmt.Errorf("chiffrement d'un mot de passe existant: %w", err)
		}
		if _, err := tx.Exec("UPDATE machines SET password = ? WHERE id = ?", encrypted, record.id); err != nil {
			return fmt.Errorf("mise à jour d'un mot de passe existant: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("validation de la migration des mots de passe: %w", err)
	}
	if len(legacyRecords) > 0 {
		if _, err := store.db.Exec("VACUUM"); err != nil {
			return fmt.Errorf("nettoyage des anciennes données SQLite: %w", err)
		}
	}
	return nil
}

func encryptPassword(password string, key []byte) (string, error) {
	if len(key) != 32 {
		return "", fmt.Errorf("clé de chiffrement indisponible")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("initialisation du chiffrement AES: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("initialisation du chiffrement GCM: %w", err)
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("génération du nonce: %w", err)
	}
	payload := aead.Seal(nonce, nonce, []byte(password), []byte(passwordEncryptionContext))
	return passwordEnvelopePrefix + base64.RawStdEncoding.EncodeToString(payload), nil
}

func decryptPassword(encrypted string, key []byte) (string, error) {
	if len(key) != 32 {
		return "", fmt.Errorf("clé de chiffrement indisponible")
	}
	if !strings.HasPrefix(encrypted, passwordEnvelopePrefix) {
		return "", fmt.Errorf("format de mot de passe chiffré inconnu")
	}
	payload, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(encrypted, passwordEnvelopePrefix))
	if err != nil {
		return "", fmt.Errorf("décodage du mot de passe chiffré: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("initialisation du déchiffrement AES: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("initialisation du déchiffrement GCM: %w", err)
	}
	if len(payload) < aead.NonceSize() {
		return "", fmt.Errorf("mot de passe chiffré tronqué")
	}
	nonce, ciphertext := payload[:aead.NonceSize()], payload[aead.NonceSize():]
	plaintext, err := aead.Open(nil, nonce, ciphertext, []byte(passwordEncryptionContext))
	if err != nil {
		return "", fmt.Errorf("authentification du mot de passe chiffré: %w", err)
	}
	return string(plaintext), nil
}

func (store *targetStore) hasEncryptionKey() bool {
	return len(store.encryptionKey) == 32
}

func (store *targetStore) listTargets() ([]Target, error) {
	rows, err := store.db.Query("SELECT id, name, address, username, password, key_path FROM machines ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("lecture des machines: %w", err)
	}
	defer rows.Close()

	targets := make([]Target, 0)
	for rows.Next() {
		var (
			target            Target
			encryptedPassword string
		)
		if err := rows.Scan(&target.ID, &target.Name, &target.Addr, &target.User, &encryptedPassword, &target.KeyPath); err != nil {
			return nil, fmt.Errorf("lecture d'une machine: %w", err)
		}
		if encryptedPassword != "" {
			if store.hasEncryptionKey() {
				target.Password, err = decryptPassword(encryptedPassword, store.encryptionKey)
				if err != nil {
					return nil, fmt.Errorf("déchiffrement du mot de passe de la machine %q: %w", target.Name, err)
				}
			} else if !strings.HasPrefix(encryptedPassword, passwordEnvelopePrefix) {
				return nil, fmt.Errorf("mot de passe non chiffré détecté pour la machine %q", target.Name)
			}
		}
		targets = append(targets, target)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("parcours des machines: %w", err)
	}
	return targets, nil
}

func (store *targetStore) addTarget(target Target) (Target, error) {
	encryptedPassword := ""
	if target.Password != "" {
		var err error
		encryptedPassword, err = encryptPassword(target.Password, store.encryptionKey)
		if err != nil {
			return Target{}, fmt.Errorf("impossible d'enregistrer un mot de passe: %w", err)
		}
	}
	result, err := store.db.Exec(
		"INSERT INTO machines (name, address, username, password, key_path) VALUES (?, ?, ?, ?, ?)",
		target.Name, target.Addr, target.User, encryptedPassword, target.KeyPath,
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
