package shares

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

func BenchmarkIncoming(b *testing.B) {
	ctx := b.Context()
	d, err := db.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer d.Close()
	cfg := &config.Config{DataDir: b.TempDir()}
	if err := d.Migrate(ctx); err != nil {
		b.Fatal(err)
	}
	if err := d.SeedDefaults(ctx, cfg); err != nil {
		b.Fatal(err)
	}
	s := NewService(d, cfg, &fakeAuth{}, nil)
	exec := func(query string, args ...any) {
		b.Helper()
		if _, err := d.Exec(ctx, query, args...); err != nil {
			b.Fatal(err)
		}
	}
	exec(`INSERT INTO users(id,email,name,group_id,created_at,updated_at) VALUES
		('owner','a@example.test','Alice','grp-user','',''),('viewer','b@example.test','Bob','grp-user','','')`)
	exec(`INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,policy_id,created_at,updated_at)
		VALUES ('docs','owner','owner','root','Docs','docs','folder','pol-local','',''),
		('team','owner','owner','docs','Team','team','folder','pol-local','',''),
		('report','owner','owner','team','Report','report','file','pol-local','','')`)
	const count = 1000
	for i := range count {
		id := fmt.Sprintf("link-%04d", i)
		token, err := s.encryptShareToken(id)
		if err != nil {
			b.Fatal(err)
		}
		exec(`INSERT INTO shares (id,owner_id,node_id,token_hash,token_enc,public_read,created_at,updated_at)
			VALUES (?,'owner','docs',?,?,0,'','')`, id, id, token)
		node := "docs"
		if i%2 == 1 {
			node = "report"
		}
		exec(`INSERT INTO share_acl (share_id,node_id,subject_type,subject_id,allow_mask,deny_mask,pinned)
			VALUES (?,?,'group','grp-user',?,0,?)`, id, node, browse, flag(i%10 == 0))
	}
	ctx = domain.ContextWithPrincipal(ctx, &domain.Principal{UserID: "viewer"})
	for _, mode := range []struct {
		name, query string
	}{
		{"all", ""},
		{"page", "?page=50&limit=10"},
	} {
		b.Run(mode.name, func(b *testing.B) {
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/shares/incoming"+mode.query, nil)
			var res *httptest.ResponseRecorder
			for b.Loop() {
				res = httptest.NewRecorder()
				s.incoming(res, req)
				if res.Code != 200 {
					b.Fatalf("status %d", res.Code)
				}
			}
			b.ReportMetric(float64(res.Body.Len()), "response-B/op")
			if mode.query == "" {
				var env struct{ Data []json.RawMessage }
				if err := json.Unmarshal(res.Body.Bytes(), &env); err != nil || len(env.Data) != count {
					b.Fatalf("items=%d err=%v", len(env.Data), err)
				}
			} else {
				var env struct {
					Data struct {
						Items []json.RawMessage
						Total int
					}
				}
				if err := json.Unmarshal(res.Body.Bytes(), &env); err != nil || env.Data.Total != count || len(env.Data.Items) != 10 {
					b.Fatalf("total=%d items=%d err=%v", env.Data.Total, len(env.Data.Items), err)
				}
			}
		})
	}
}
