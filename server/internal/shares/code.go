package shares

import (
	"errors"
	"net/http"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

type shareCodeDTO struct {
	ID          string `json:"id"`
	HasPassword bool   `json:"has_password"`
	Available   bool   `json:"available"`
	ExtractCode string `json:"extract_code,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func shareCodeContext(shareID, ownerID, passwordHash string) string {
	return "share:extract-code:" + shareID + ":" + ownerID + ":" + passwordHash
}

func (s *Service) sealExtractCode(shareID, ownerID, passwordHash, plain string) (string, error) {
	if s.cfg == nil {
		return "", errors.New("missing config")
	}
	if strings.TrimSpace(plain) == "" || strings.TrimSpace(passwordHash) == "" {
		return "", errors.New("missing extract code")
	}
	return s.cfg.Seal(plain, shareCodeContext(shareID, ownerID, passwordHash))
}

func (s *Service) openExtractCode(sh *shareRow) (string, bool) {
	if s.cfg == nil || sh == nil || !sh.HasPassword || strings.TrimSpace(sh.PasswordHash) == "" || strings.TrimSpace(sh.PasswordEnc) == "" {
		return "", false
	}
	plain, err := s.cfg.OpenSecret(sh.PasswordEnc, shareCodeContext(sh.ID, sh.OwnerID, sh.PasswordHash))
	if err != nil || plain == "" {
		return "", false
	}
	return plain, true
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func (s *Service) handleGetShareCode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	ctx := r.Context()
	p := domain.PrincipalFromContext(ctx)
	if p == nil {
		httpwrap.WriteError(w, r, statusErr(http.StatusUnauthorized, domain.CodeSessionExpired, "登录已过期", false))
		return
	}
	if p.TokenScope != "" || p.SessionID == "" {
		httpwrap.WriteError(w, r, errForbidden("请使用登录会话查看提取码"))
		return
	}
	sh, ae := s.editableLink(r, false)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if !sh.HasPassword || strings.TrimSpace(sh.PasswordHash) == "" {
		httpwrap.WriteError(w, r, statusErr(http.StatusNotFound, domain.CodeResourceNotFound, "该分享未设置提取码", false))
		return
	}
	st, err := db.Settings(ctx, s.database, s.cfg)
	if err != nil {
		httpwrap.WriteError(w, r, asError(err))
		return
	}
	candidate := *sh
	sc, ae := openShare(ctx, s.database, &candidate, st)
	if ae != nil {
		httpwrap.WriteError(w, r, ae)
		return
	}
	if sh.Collection != "" {
		var live bool
		if err := s.database.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM share_items i JOIN nodes n ON n.id=i.node_id
			WHERE i.share_id=? AND n.owner_id=? AND n.deleted_at IS NULL)`, sh.ID, sh.OwnerID).Scan(&live); err != nil {
			httpwrap.WriteError(w, r, asError(err))
			return
		}
		if !live {
			httpwrap.WriteError(w, r, errNotFound())
			return
		}
	}
	if sh.SourceID != "" && !sc.Root.visible() {
		httpwrap.WriteError(w, r, errNotFound())
		return
	}
	code, ok := s.openExtractCode(sh)
	s.recordAudit(r, p, "share.view_code", sh.ID, map[string]any{"available": ok})
	if !ok {
		httpwrap.WriteJSON(w, r, http.StatusOK, shareCodeDTO{
			ID:          sh.ID,
			HasPassword: true,
			Available:   false,
			Reason:      "unavailable",
		})
		return
	}
	httpwrap.WriteJSON(w, r, http.StatusOK, shareCodeDTO{
		ID:          sh.ID,
		HasPassword: true,
		Available:   true,
		ExtractCode: code,
	})
}
