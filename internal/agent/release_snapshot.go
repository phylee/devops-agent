package agent

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

func (e *Engine) initSnapshots() error {
	if _, err := e.db.Exec(`PRAGMA secure_delete=ON;
 CREATE TABLE IF NOT EXISTS release_snapshots(id TEXT PRIMARY KEY, body BLOB NOT NULL)`); err != nil {
		return err
	}
	path := filepath.Join(e.Dir, "config", "release-snapshot.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		var exists bool
		if err = e.db.QueryRow("SELECT EXISTS(SELECT 1 FROM release_snapshots) OR EXISTS(SELECT 1 FROM file_changes)").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			key = make([]byte, 32)
			if _, err = rand.Read(key); err != nil {
				return err
			}
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			if err = os.WriteFile(path, key, 0600); err != nil {
				return err
			}
		}
	} else if err != nil {
		return err
	}
	if len(key) == 32 {
		block, err := aes.NewCipher(key)
		if err != nil {
			return err
		}
		e.snapshotCipher, err = cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return err
		}
	}
	// Migrate one record at a time without exposing the old payload through Release.
	migrated := false
	var cursor int64
	for {
		var id string
		var raw []byte
		err = e.db.QueryRow(`SELECT rowid,id,json_extract(data,'$.ManifestSnapshot') FROM objects WHERE rowid>? AND kind='release' AND json_array_length(data,'$.ManifestSnapshot')>0 ORDER BY rowid LIMIT 1`, cursor).Scan(&cursor, &id, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return err
		}
		if e.snapshotCipher == nil {
			return errors.New("缺少快照密钥，无法迁移旧清单")
		}
		tx, err := e.db.Begin()
		if err != nil {
			return err
		}
		if err = e.sealSnapshot(tx, id, raw); err == nil {
			_, err = tx.Exec(`UPDATE objects SET data=json_set(json_remove(data,'$.ManifestSnapshot'),'$.HasSnapshot',json('true')) WHERE kind='release' AND id=?`, id)
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		migrated = true
	}
	if migrated {
		if _, err = e.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return err
		}
	}
	return e.pruneSnapshots(time.Now())
}

func (e *Engine) sealSnapshot(tx *sql.Tx, id string, b []byte) error {
	if e.snapshotCipher == nil {
		return errors.New("请恢复发布快照密钥")
	}
	sealed := e.snapshotCipher.Seal(nil, nil, b, []byte(id))
	_, err := tx.Exec("INSERT INTO release_snapshots(id,body) VALUES(?,?)", id, sealed)
	return err
}

func (e *Engine) storePreview(r Release) error {
	if len(r.ManifestSnapshot) == 0 {
		return put(e.db, "release", r.ID, r)
	}
	raw, err := json.Marshal(r.ManifestSnapshot)
	if err != nil {
		return err
	}
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = e.sealSnapshot(tx, r.ID, raw); err != nil {
		return err
	}
	r.HasSnapshot = true
	if err = put(tx, "release", r.ID, r); err != nil {
		return err
	}
	return tx.Commit()
}

func (e *Engine) loadSnapshot(r *Release) error {
	if !r.HasSnapshot {
		return nil
	}
	if e.snapshotCipher == nil {
		return errors.New("请恢复发布快照密钥")
	}
	var sealed []byte
	if err := e.db.QueryRow("SELECT body FROM release_snapshots WHERE id=?", r.ID).Scan(&sealed); err != nil {
		return err
	}
	raw, err := e.snapshotCipher.Open(nil, nil, sealed, []byte(r.ID))
	if err != nil {
		return errors.New("清单快照校验失败，请检查密钥和数据库")
	}
	return json.Unmarshal(raw, &r.ManifestSnapshot)
}

// Retain in-flight records and the latest two verified snapshots per target.
func (e *Engine) pruneSnapshots(now time.Time) error {
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`WITH ranked AS (
 SELECT id,json_extract(data,'$.State') state,json_extract(data,'$.Expires') expires,
 row_number() OVER(PARTITION BY json_extract(data,'$.Project'),json_extract(data,'$.Environment'),json_extract(data,'$.TargetIdentity'),json_extract(data,'$.State') ORDER BY rowid DESC) n
 FROM objects WHERE kind='release' AND json_extract(data,'$.HasSnapshot')=1)
 DELETE FROM release_snapshots WHERE id IN (SELECT id FROM ranked WHERE
 (state='待授权' AND julianday(expires)<julianday(?)) OR (state='已验证' AND n>2 AND julianday(expires)<julianday(?)))`, now.UTC().Format(time.RFC3339), now.AddDate(0, 0, -30).UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE objects SET data=json_remove(data,'$.HasSnapshot') WHERE kind='release' AND json_extract(data,'$.HasSnapshot')=1 AND id NOT IN (SELECT id FROM release_snapshots)`); err != nil {
		return err
	}
	return tx.Commit()
}
