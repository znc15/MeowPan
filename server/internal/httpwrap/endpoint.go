package httpwrap

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/meowpan/server/internal/domain"
)

func Endpoint(status int, fn func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, e := fn(r)
		if e != nil {
			var ae *domain.APIError
			if errors.Is(e, sql.ErrNoRows) {
				ae = domain.NewAPIError(404, domain.CodeResourceNotFound, "记录不存在", false)
			} else if !errors.As(e, &ae) {
				ae = domain.NewAPIError(500, domain.CodeInternalError, "操作失败", true)
			}
			WriteError(w, r, ae)
			return
		}
		if status == 204 {
			WriteNoContent(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		WriteJSON(w, r, status, v)
	}
}
