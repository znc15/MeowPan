package db

import (
	"context"
	"database/sql"
	"errors"

	"github.com/meowpan/server/internal/config"
)

// SharePurchased accepts the account entitlement or a guest purchase on the same browser.
func (d *DB) SharePurchased(ctx context.Context, shareID, userID, receipt string) (bool, error) {
	return HasSharePurchase(ctx, d, shareID, userID, receipt)
}

func HasSharePurchase(ctx context.Context, q Reader, shareID, userID, receipt string) (bool, error) {
	guest := ""
	if receipt != "" {
		guest = config.SecretID("guest", receipt)
	}
	paid, _, err := SharePurchaseByGuestID(ctx, q, shareID, userID, guest)
	return paid, err
}

// SharePurchaseByGuestID returns only a guest ID backed by a paid order on this link.
// Keep that entitlement even if the account also has a purchase.
func SharePurchaseByGuestID(ctx context.Context, q Reader, shareID, userID, guestID string) (bool, string, error) {
	query := `SELECT guest_id FROM orders WHERE type='share' AND product_id=? AND status='paid'
 AND ((user_id<>'' AND user_id=?) OR (guest_id<>'' AND guest_id=?))
 ORDER BY guest_id DESC LIMIT 1`
	if tx, ok := q.(*Tx); ok && tx.dialect == DialectPostgres {
		query += " FOR SHARE"
	}
	var matched string
	err := q.QueryRow(ctx, query, shareID, userID, guestID).Scan(&matched)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	return err == nil, matched, err
}
