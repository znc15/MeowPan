package httpwrap

import (
	"net/http"
	"strconv"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
)

type HistoryPage struct {
	Limit, Offset      int
	page, pages, total int
}

// History keeps the original recent-items response when no page is requested.
func History(r *http.Request, q db.Reader, recent int, countSQL string, args ...any) (HistoryPage, error) {
	params := r.URL.Query()
	if !params.Has("page") {
		return HistoryPage{Limit: recent}, nil
	}
	n, err := strconv.Atoi(params.Get("page"))
	if err != nil || n < 1 {
		return HistoryPage{}, domain.NewAPIError(http.StatusBadRequest, domain.CodeInvalidArgument, "页码必须为正整数", false)
	}
	p := HistoryPage{Limit: 10}
	if err := q.QueryRow(r.Context(), countSQL, args...).Scan(&p.total); err != nil {
		return p, err
	}
	p.pages = max(1, (p.total+p.Limit-1)/p.Limit)
	p.page = min(n, p.pages)
	p.Offset = (p.page - 1) * p.Limit
	return p, nil
}

func (p HistoryPage) Result(data map[string]any) map[string]any {
	if p.page > 0 {
		data["page"], data["pages"], data["total"] = p.page, p.pages, p.total
	}
	return data
}
