package shares

import (
	"net/http"

	"github.com/meowpan/server/internal/domain"
)

// CheckoutShare checks the same link lifetime, node and extraction cookie as the public viewer.
func (s *Service) CheckoutShare(r *http.Request) (string, error) {
	sc, ae := s.loadPublicShare(r)
	if ae != nil {
		return "", ae
	}
	if sc.Share.HasPassword && !s.hasValidUnlock(r, sc.Share) {
		return "", domain.NewAPIError(403, domain.CodePermissionDenied, "请先输入提取码", false)
	}
	if sc.Root.visible() {
		return sc.Share.ID, nil
	}
	// Orders cover the link, even when only one nested item is shared.
	for id, g := range sc.Rules {
		if g.allow == 0 {
			continue
		}
		item, ae := sc.resolve(r.Context(), s.database, id)
		if ae != nil && ae.HTTPStatus >= 500 {
			return "", ae
		}
		if ae == nil && item.visible() {
			return sc.Share.ID, nil
		}
	}
	return "", errForbidden("无权访问该资源")
}
