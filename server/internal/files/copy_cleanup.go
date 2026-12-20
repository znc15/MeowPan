package files

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/meowpan/server/internal/auth"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

// Paid and delegated links are checked in full by the worker. A revoked or
// expired link must also stop consuming space when the job is paused.
func (s *Service) stopInvalidCopies(ctx context.Context) error {
	expired := "julianday(s.expires_at)<=julianday('now')"
	if s.database.Dialect == db.DialectPostgres {
		expired = "s.expires_at::timestamptz<=CURRENT_TIMESTAMP"
	}
	var ids []string
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE jobs SET status='failed',stage='failed',lease_until=NULL,error_code=?,error_message=?,updated_at=?
			WHERE status IN ('running','queued','paused') AND id IN (
			  SELECT p.job_id FROM copy_plans p LEFT JOIN shares s ON s.id=p.share_id
			  WHERE p.share_id<>'' AND p.operation_id<>'' AND
			  (s.id IS NULL OR s.revoked_at IS NOT NULL OR s.auth_version<>p.auth_version OR `+expired+`)
			) RETURNING id`, domain.CodePermissionDenied, "分享已失效或权限已更改，请重新打开分享", nowString())
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if err := DiscardCopyTx(ctx, tx, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		s.jobs.(copyQueue).NotifyChange(ctx, id, true)
	}
	return nil
}

// Detach the reservation and object keys in one transaction. A manual retry can
// then reserve fresh space while unavailable stores wait for the next sweep.
func DiscardCopyTx(ctx context.Context, tx *db.Tx, id string) error {
	var uid, op string
	err := tx.QueryRow(ctx, tx.ForUpdate(`SELECT j.user_id,p.operation_id FROM jobs j JOIN copy_plans p ON p.job_id=j.id
			WHERE j.id=? AND j.status IN ('failed','canceled') AND p.operation_id<>''`), id).Scan(&uid, &op)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if err = auth.ReleaseQuotaTx(ctx, tx, uid, op); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE copy_stages SET discarded=1 WHERE job_id=?", id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE copy_plans SET operation_id='' WHERE job_id=?", id)
	return err
}

// ReconcileCopies also runs after a worker crash: incomplete writes from an
// earlier attempt can never be published by a replacement worker.
func (s *Service) ReconcileCopies(ctx context.Context) error {
	if err := s.stopInvalidCopies(ctx); err != nil {
		return err
	}
	var pending error
	rows, err := s.database.Query(ctx, `SELECT c.storage_key,c.policy_id FROM copy_stages c JOIN jobs j ON j.id=c.job_id
		WHERE c.discarded=1 OR (c.object_json='' AND (c.attempt<>j.attempt OR j.status<>'running'))`)
	if err != nil {
		return err
	}
	byPolicy := make(map[string][]string)
	for rows.Next() {
		var key, policy string
		if err := rows.Scan(&key, &policy); err != nil {
			rows.Close()
			return err
		}
		byPolicy[policy] = append(byPolicy[policy], key)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for policy, keys := range byPolicy {
		d, ae := domain.DriverForIO(ctx, s.storageReg, policy)
		if ae != nil || d == nil {
			pending = errors.New("清理复制任务时存储不可用")
			continue
		}
		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return err
			}
			del, cancel := context.WithTimeout(ctx, 15*time.Second)
			e := d.DeleteObject(del, key)
			cancel()
			if e != nil {
				pending = errors.New("清理复制对象失败")
				continue
			}
			if _, e = s.database.Exec(ctx, `DELETE FROM copy_stages WHERE storage_key=? AND (discarded=1 OR object_json='')`, key); e != nil {
				pending = e
			}
		}
	}
	return pending
}
