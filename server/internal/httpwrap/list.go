package httpwrap

import (
	"net/http"
	"strconv"

	"github.com/meowpan/server/internal/domain"
)

// ListPage is the numbered page used by jobs, shares and trash.
type ListPage struct {
	Total      int `json:"total"`
	Page       int `json:"page"`
	Limit      int `json:"limit"`
	TotalPages int `json:"total_pages"`
}

func ParseListPage(r *http.Request) (ListPage, *domain.APIError) {
	params := r.URL.Query()
	p := ListPage{Page: 1, Limit: 10}
	for key, dst := range map[string]*int{"page": &p.Page, "limit": &p.Limit} {
		if params.Has(key) {
			n, err := strconv.ParseInt(params.Get(key), 10, 32)
			if err != nil || n < 1 {
				return p, domain.NewAPIError(400, domain.CodeInvalidArgument, key+" 必须为正整数", false)
			}
			*dst = int(n)
		}
	}
	p.Limit = min(p.Limit, 100)
	return p, nil
}

func (p *ListPage) SetTotal(total int) {
	p.Total = total
	p.TotalPages = (total + p.Limit - 1) / p.Limit
	p.Page = min(p.Page, max(1, p.TotalPages))
}

func (p ListPage) Offset() int {
	return (p.Page - 1) * p.Limit
}
