package auth

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type quotaReservationRow struct {
	userID string
	bytes  int64
	status string
}

func lockUserQuota(ctx context.Context, tx *db.Tx, userID string) (limit, used, reserved int64, err error) {
	query := tx.ForUpdate(`SELECT quota_limit_bytes, quota_used_bytes, quota_reserved_bytes FROM users WHERE id = ?`)
	err = tx.QueryRow(ctx, query, userID).Scan(&limit, &used, &reserved)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "用户不存在", false)
	}
	return limit, used, reserved, err
}

func loadReservation(ctx context.Context, tx *db.Tx, operationID string) (*quotaReservationRow, error) {
	var row quotaReservationRow
	err := tx.QueryRow(ctx, `SELECT user_id, bytes, status FROM quota_reservations WHERE operation_id = ?`, operationID).
		Scan(&row.userID, &row.bytes, &row.status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// quotaShortfall returns the bytes missing to satisfy req against limit/used/reserved.
func quotaShortfall(limit, used, reserved, req int64) (int64, bool) {
	if req < 0 {
		return 0, false
	}
	if used > math.MaxInt64-reserved {
		return req, false
	}
	total := used + reserved
	if total > limit {
		over := total - limit
		if req > math.MaxInt64-over {
			return math.MaxInt64, false
		}
		return req + over, false
	}
	available := limit - total
	if req > available {
		return req - available, false
	}
	return 0, true
}

func quotaExceededError(shortfall, limit, used, reserved int64) *domain.APIError {
	apiErr := domain.NewAPIError(http.StatusConflict, domain.CodeQuotaExceeded, "存储空间不足", false)
	apiErr.Params = map[string]any{
		"required_bytes":       domain.FormatBytesString(shortfall),
		"quota_limit_bytes":    domain.FormatBytesString(limit),
		"quota_used_bytes":     domain.FormatBytesString(used),
		"quota_reserved_bytes": domain.FormatBytesString(reserved),
	}
	return apiErr
}

// ReserveQuota atomically reserves bytes keyed by operationID (idempotent).
func (s *Service) ReserveQuota(ctx context.Context, userID, operationID string, bytes int64) *domain.APIError {
	return apiErrorFrom(s.database.WithTx(ctx, func(tx *db.Tx) error {
		return ReserveQuotaTx(ctx, tx, userID, operationID, bytes)
	}))
}

func ReserveQuotaTx(ctx context.Context, tx *db.Tx, userID, operationID string, bytes int64) error {
	if bytes < 0 {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "预留字节数不能为负", false)
	}
	if strings.TrimSpace(operationID) == "" {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "操作 ID 不能为空", false)
	}
	limit, used, reserved, err := lockUserQuota(ctx, tx, userID)
	if err != nil {
		return err
	}
	existing, err := loadReservation(ctx, tx, operationID)
	if err != nil {
		return err
	}
	if existing != nil {
		if existing.userID != userID {
			return domain.NewAPIError(http.StatusConflict, domain.CodeIdempotencyClash, "操作 ID 已被其他用户使用", false)
		}
		if existing.bytes != bytes {
			return domain.NewAPIError(http.StatusConflict, domain.CodeIdempotencyClash, "操作 ID 与预留参数不一致", false)
		}
		// Already reserved, committed, or released: idempotent no-op.
		return nil
	}
	shortfall, ok := quotaShortfall(limit, used, reserved, bytes)
	if !ok {
		return quotaExceededError(shortfall, limit, used, reserved)
	}
	nowStr := formatTime(time.Now())
	if _, err := tx.Exec(ctx, `
			INSERT INTO quota_reservations (operation_id, user_id, bytes, status, created_at, updated_at)
			VALUES (?, ?, ?, 'reserved', ?, ?)
		`, operationID, userID, bytes, nowStr, nowStr); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
			UPDATE users SET quota_reserved_bytes = quota_reserved_bytes + ?, updated_at = ? WHERE id = ?
		`, bytes, nowStr, userID); err != nil {
		return err
	}
	return nil
}

// CommitQuota atomically transitions a reservation to committed (idempotent).
func (s *Service) CommitQuota(ctx context.Context, userID, operationID string, actualBytes int64) *domain.APIError {
	if actualBytes < 0 {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "实际字节数不能为负", false)
	}
	if strings.TrimSpace(operationID) == "" {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "操作 ID 不能为空", false)
	}
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		_, used, reserved, err := lockUserQuota(ctx, tx, userID)
		if err != nil {
			return err
		}
		existing, err := loadReservation(ctx, tx, operationID)
		if err != nil {
			return err
		}
		if existing == nil || existing.userID != userID {
			return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "配额预留不存在", false)
		}
		switch existing.status {
		case "committed":
			return nil
		case "released":
			return domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "配额预留已释放，无法提交", false)
		case "reserved":
			newReserved := reserved - existing.bytes
			if newReserved < 0 {
				newReserved = 0
			}
			newUsed := int64(math.MaxInt64)
			if actualBytes <= math.MaxInt64-used {
				newUsed = used + actualBytes
			}
			nowStr := formatTime(time.Now())
			if _, err := tx.Exec(ctx, `
				UPDATE users SET quota_reserved_bytes = ?, quota_used_bytes = ?, updated_at = ? WHERE id = ?
			`, newReserved, newUsed, nowStr, userID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE quota_reservations SET status = 'committed', updated_at = ? WHERE operation_id = ? AND user_id = ? AND status = 'reserved'
			`, nowStr, operationID, userID); err != nil {
				return err
			}
			return nil
		default:
			return errors.New("unknown quota reservation status: " + existing.status)
		}
	})
	return apiErrorFrom(err)
}

// ReleaseQuota atomically releases a reserved reservation (idempotent).
func (s *Service) ReleaseQuota(ctx context.Context, userID, operationID string) *domain.APIError {
	return apiErrorFrom(s.database.WithTx(ctx, func(tx *db.Tx) error {
		return ReleaseQuotaTx(ctx, tx, userID, operationID)
	}))
}

func ReleaseQuotaTx(ctx context.Context, tx *db.Tx, userID, operationID string) error {
	if strings.TrimSpace(operationID) == "" {
		return domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "操作 ID 不能为空", false)
	}
	_, _, reserved, err := lockUserQuota(ctx, tx, userID)
	if err != nil {
		return err
	}
	existing, err := loadReservation(ctx, tx, operationID)
	if err != nil {
		return err
	}
	if existing == nil || existing.userID != userID {
		return domain.NewAPIError(http.StatusNotFound, domain.CodeResourceNotFound, "配额预留不存在", false)
	}
	switch existing.status {
	case "released":
		return nil
	case "committed":
		return domain.NewAPIError(http.StatusConflict, domain.CodeVersionConflict, "配额预留已提交，无法释放", false)
	case "reserved":
		newReserved := reserved - existing.bytes
		if newReserved < 0 {
			newReserved = 0
		}
		nowStr := formatTime(time.Now())
		if _, err := tx.Exec(ctx, `
				UPDATE users SET quota_reserved_bytes = ?, updated_at = ? WHERE id = ?
			`, newReserved, nowStr, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
				UPDATE quota_reservations SET status = 'released', updated_at = ? WHERE operation_id = ? AND user_id = ? AND status = 'reserved'
			`, nowStr, operationID, userID); err != nil {
			return err
		}
		return nil
	default:
		return errors.New("unknown quota reservation status: " + existing.status)
	}
}

// AdjustUsedQuota atomically increments or decrements quota_used_bytes.
func (s *Service) AdjustUsedQuota(ctx context.Context, userID string, deltaBytes int64) *domain.APIError {
	err := s.database.WithTx(ctx, func(tx *db.Tx) error {
		limit, used, reserved, err := lockUserQuota(ctx, tx, userID)
		if err != nil {
			return err
		}
		var newUsed int64
		if deltaBytes > 0 {
			shortfall, ok := quotaShortfall(limit, used, reserved, deltaBytes)
			if !ok {
				return quotaExceededError(shortfall, limit, used, reserved)
			}
			newUsed = used + deltaBytes
		} else if deltaBytes < 0 {
			if used == 0 || deltaBytes < -used {
				newUsed = 0
			} else {
				newUsed = used + deltaBytes
				if newUsed < 0 {
					newUsed = 0
				}
			}
		} else {
			return nil
		}
		nowStr := formatTime(time.Now())
		if _, err := tx.Exec(ctx, `UPDATE users SET quota_used_bytes = ?, updated_at = ? WHERE id = ?`, newUsed, nowStr, userID); err != nil {
			return err
		}
		return nil
	})
	return apiErrorFrom(err)
}
