package auth

import (
	"crypto/subtle"
	"net/http"
	"time"

	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

// RequireAuth authenticates the session cookie and injects *domain.Principal into context.
func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, apiErr := s.authenticate(r)
		if apiErr != nil {
			httpwrap.WriteError(w, r, apiErr)
			return
		}
		if e := s.database.ExpireBenefits(r.Context(), p.UserID); e != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
		ctx := domain.ContextWithPrincipal(r.Context(), p)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// OptionalAuth attaches a Principal when a valid session cookie is present, otherwise continues.
func (s *Service) OptionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, apiErr := s.authenticate(r)
		if apiErr != nil || p == nil {
			next.ServeHTTP(w, r)
			return
		}
		if e := s.database.ExpireBenefits(r.Context(), p.UserID); e != nil {
			httpwrap.WriteError(w, r, internalError())
			return
		}
		ctx := domain.ContextWithPrincipal(r.Context(), p)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireRole restricts the authenticated actor to one of the allowed roles.
func (s *Service) RequireRole(roles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := domain.PrincipalFromContext(r.Context())
			if p == nil {
				httpwrap.WriteError(w, r, sessionExpiredError())
				return
			}
			if _, ok := allowed[p.Role]; !ok {
				httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "无权执行此操作", false))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireCSRF validates Origin and X-CSRF-Token on mutating requests.
func (s *Service) RequireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := domain.PrincipalFromContext(r.Context()); !isMutatingMethod(r.Method) || p != nil && p.TokenScope == "write" {
			next.ServeHTTP(w, r)
			return
		}
		if !httpwrap.ValidateOrigin(r, s.cfg.AllowedOrigins) {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "请求来源校验失败", false))
			return
		}
		p := domain.PrincipalFromContext(r.Context())
		headerToken := r.Header.Get("X-CSRF-Token")
		if p == nil || p.CSRFToken == "" || headerToken == "" ||
			subtle.ConstantTimeCompare([]byte(headerToken), []byte(p.CSRFToken)) != 1 {
			httpwrap.WriteError(w, r, domain.NewAPIError(http.StatusForbidden, domain.CodePermissionDenied, "CSRF 令牌校验失败", false))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// VerifyRecentAuth checks whether the actor authenticated within maxAge.
func (s *Service) VerifyRecentAuth(p *domain.Principal, maxAge time.Duration) bool {
	if p == nil || p.LastAuthAt.IsZero() || maxAge <= 0 {
		return false
	}
	return time.Since(p.LastAuthAt) <= maxAge
}
