package db

import (
	"testing"

	"github.com/meowpan/server/migrations"
)

func TestBillingUpgrade(t *testing.T) {
	d, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	run := func(file string) {
		raw, e := migrations.FS.ReadFile("sqlite/" + file)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = d.SQL.ExecContext(t.Context(), string(raw)); e != nil {
			t.Fatalf("%s: %v", file, e)
		}
	}
	run("001_init.sql")
	run("002_admin_console.sql")
	run("003_complete_netdisk.sql")
	_, e = d.SQL.ExecContext(t.Context(), `
 INSERT INTO users(id,email,name,group_id,created_at,updated_at) VALUES('buyer','buyer@example.test','Buyer','grp-pro','now','now');
 INSERT INTO orders(id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,payment_method,quota_bytes,group_id,duration_days,created_at)
 VALUES('o','no','buyer','plan','plan-pro','Pro','monthly',1900,'refunded','manual',500000000000,'grp-pro',0,'now');
 INSERT INTO redeem_codes(id,code,type,max_uses,used_count,created_at) VALUES('rc-id','legacy-ciphertext','quota',2,1,'now');
 INSERT INTO billing_grants(user_id,source_id,plan_id,group_id,quota_bytes,created_at,term_cycle,term_days) VALUES('buyer','rc-id','','',500,'now','once',0);`)
	if e != nil {
		t.Fatal(e)
	}
	run("004_billing.sql")
	var ok bool
	e = d.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM orders o JOIN billing_redemptions r ON r.user_id=o.user_id JOIN redeem_codes c ON c.id=r.code_id WHERE o.order_no='no' AND o.quota_bytes=500000000000 AND o.refunded_cents=1900 AND c.id=c.code AND c.used_count=1)`).Scan(&ok)
	if e != nil || !ok {
		t.Fatal("missing migrated purchase or redemption", e)
	}
}
