package db

import (
	"context"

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
	var found bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE type='share' AND product_id=? AND status='paid'
 AND ((user_id<>'' AND user_id=?) OR (guest_id<>'' AND guest_id=?)))`, shareID, userID, guest).Scan(&found)
	return found, err
}
