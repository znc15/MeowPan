package files

import (
	"context"
	"net/http"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/meowpan/server/internal/config"
	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
	"github.com/meowpan/server/internal/storage"
)

var directDrivers = func() map[string]bool {
	drivers := make(map[string]bool)
	for _, d := range storage.DriverCatalog() {
		if d.Category == storage.DriverCategoryLocal || d.Category == storage.DriverCategoryS3Compatible {
			drivers[d.Driver] = true
		}
	}
	return drivers
}()

func (s *Service) directSharingAllowed(ctx context.Context, uid string) bool {
	var allowed bool
	err := s.database.QueryRow(ctx, `SELECT g.share_enabled FROM users u JOIN groups g ON g.id=u.group_id
		WHERE u.id=? AND u.status='active'`, uid).Scan(&allowed)
	return err == nil && allowed
}

func (s *Service) directPolicies(ctx context.Context, uid string) map[string]bool {
	rows, err := s.database.Query(ctx, "SELECT p.id,p.driver"+storage.PolicyGrantSQL, uid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	allowed := make(map[string]bool)
	for rows.Next() {
		var policy, driver string
		if rows.Scan(&policy, &driver) != nil {
			return nil
		}
		allowed[policy] = directDrivers[driver]
	}
	if rows.Err() != nil {
		return nil
	}
	return allowed
}

// A folder preference applies to descendants without changing the policy of
// existing files. Keep the inherited preference separate from the node default.
func (s *Service) directFolderPolicy(ctx context.Context, uid, id, fallback string, allowed map[string]bool) (string, bool) {
	prefs, ae := s.preferences(ctx, uid, id)
	if ae != nil {
		return "", false
	}
	for _, p := range prefs {
		if eligible, granted := allowed[p.Policy]; granted {
			return p.Policy, eligible
		}
	}
	return "", allowed[fallback]
}

// The grant follows the root's ID. Resolve the current child names at every
// request so a move out of the tree immediately drops the old path.
func (s *Service) directChild(ctx context.Context, uid, space, parent, relative, inherited string, allowed map[string]bool) string {
	for {
		part, rest, more := strings.Cut(relative, "/")
		name := norm.NFC.String(part)
		if !safeName(name) {
			return ""
		}
		var id, kind, policy, objectPolicy, preference string
		err := s.database.QueryRow(ctx, `SELECT n.id,n.kind,n.policy_id,COALESCE(o.policy_id,''),COALESCE(fp.policy_id,'')
			FROM nodes n
			LEFT JOIN objects o ON o.id=n.object_id
			LEFT JOIN folder_policies fp ON fp.node_id=n.id
			WHERE n.owner_id=? AND n.space_id=? AND n.parent_id=? AND n.normalized_name=?
				AND n.deleted_at IS NULL`, uid, space, parent, name).Scan(&id, &kind, &policy, &objectPolicy, &preference)
		if err != nil {
			return ""
		}
		if !more {
			if kind == "file" && allowed[policy] && allowed[objectPolicy] {
				return id
			}
			return ""
		}
		if _, granted := allowed[preference]; granted {
			inherited = preference
		}
		if inherited != "" {
			policy = inherited
		}
		if kind != "folder" || !allowed[policy] {
			return ""
		}
		parent, relative = id, rest
	}
}

func (s *Service) direct(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; base-uri 'none'; form-action 'none'")

	ctx := r.Context()
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil || !st.PublicShareEnabled {
		httpwrap.WriteError(w, r, errNotFound())
		return
	}
	linkID := config.SecretID("link", r.PathValue("token"))
	var uid, id, kind, space, policy string
	err = s.database.QueryRow(ctx, `SELECT d.user_id,d.node_id,n.kind,n.space_id,n.policy_id FROM direct_links d
		JOIN nodes n ON n.id=d.node_id AND n.owner_id=d.user_id AND n.deleted_at IS NULL
		WHERE d.id=? AND d.revoked_at IS NULL AND (d.expires_at IS NULL OR d.expires_at>?)
			AND (d.max_downloads=0 OR d.downloads<d.max_downloads)`, linkID, domain.NowUTC()).Scan(&uid, &id, &kind, &space, &policy)
	if err != nil || s.database.ExpireBenefits(ctx, uid) != nil || !s.directSharingAllowed(ctx, uid) {
		httpwrap.WriteError(w, r, errNotFound())
		return
	}

	relative := r.PathValue("filename")
	escaped := r.URL.EscapedPath()
	if kind == "folder" {
		// ServeMux has already unescaped each segment once. Encoded separators
		// must not turn a single name into additional directory levels.
		allowed := s.directPolicies(ctx, uid)
		inherited, ok := s.directFolderPolicy(ctx, uid, id, policy, allowed)
		if strings.Contains(strings.ToLower(escaped), "%2f") || !ok {
			httpwrap.WriteError(w, r, errNotFound())
			return
		}
		id = s.directChild(ctx, uid, space, id, relative, inherited, allowed)
	} else if kind != "file" || relative == "" || strings.Count(escaped, "/") != 3 {
		id = ""
	}
	if id == "" {
		httpwrap.WriteError(w, r, errNotFound())
		return
	}
	r.SetPathValue("id", id)
	r.SetPathValue("link_id", linkID)
	s.serveDownload(w, r.WithContext(domain.ContextWithPrincipal(ctx, &domain.Principal{UserID: uid})), kind == "folder")
}
