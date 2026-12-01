package httpx

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/kittiBank/proptech-api/internal/platform/apperr"
)

// Pagination is meta.pagination: PagePagination or CursorPagination.
type Pagination interface{ isPagination() }

// PagePagination is meta.pagination for page-numbered lists.
type PagePagination struct {
	Page       int `json:"page"`
	PageSize   int `json:"pageSize"`
	Total      int `json:"total"`
	TotalPages int `json:"totalPages"`
}

// CursorPagination is meta.pagination for cursor lists (chat, notifications). NextCursor is nil on the last page.
type CursorPagination struct {
	NextCursor *string `json:"nextCursor"`
	Limit      int     `json:"limit"`
}

func (PagePagination) isPagination()   {}
func (CursorPagination) isPagination() {}

// PageRule is an endpoint's page size default and maximum (they follow the FE constants per endpoint).
type PageRule struct {
	Default int
	Max     int
}

// DefaultPageRule is API_SPEC §2: pageSize default 20, max 100.
var DefaultPageRule = PageRule{Default: 20, Max: 100}

// PageQuery is the parsed ?page=&pageSize=.
type PageQuery struct {
	Page     int
	PageSize int
}

// Offset is the number of rows to skip.
func (q PageQuery) Offset() int { return (q.Page - 1) * q.PageSize }

// ParsePage reads ?page= (default 1) and ?pageSize= (rule.Default, at most rule.Max). Bad values are 422.
func ParsePage(r *http.Request, rule PageRule) (PageQuery, error) {
	q := r.URL.Query()
	fields := map[string]string{}
	page, ok := intParam(q.Get("page"), 1, 1, 0)
	if !ok {
		fields["page"] = "ต้องเป็นจำนวนเต็มตั้งแต่ 1 ขึ้นไป"
	}
	size, ok := intParam(q.Get("pageSize"), rule.Default, 1, rule.Max)
	if !ok {
		fields["pageSize"] = fmt.Sprintf("ต้องเป็นจำนวนเต็ม 1–%d", rule.Max)
	}
	if len(fields) > 0 {
		return PageQuery{}, apperr.Validation(fields)
	}
	return PageQuery{Page: page, PageSize: size}, nil
}

// NewPagePagination builds meta.pagination from the query and the total row count.
func NewPagePagination(q PageQuery, total int) PagePagination {
	pages := 0
	if q.PageSize > 0 {
		pages = (total + q.PageSize - 1) / q.PageSize
	}
	return PagePagination{Page: q.Page, PageSize: q.PageSize, Total: total, TotalPages: pages}
}

// CursorRule is a cursor endpoint's limit default and maximum.
type CursorRule struct {
	Default int
	Max     int
}

// CursorQuery is the parsed ?cursor=&limit=. Cursor is opaque to httpx; the module encodes and decodes it.
type CursorQuery struct {
	Cursor string
	Limit  int
}

// ParseCursor reads ?cursor= and ?limit= (rule.Default, at most rule.Max). Bad values are 422.
func ParseCursor(r *http.Request, rule CursorRule) (CursorQuery, error) {
	q := r.URL.Query()
	limit, ok := intParam(q.Get("limit"), rule.Default, 1, rule.Max)
	if !ok {
		return CursorQuery{}, apperr.Validation(map[string]string{"limit": fmt.Sprintf("ต้องเป็นจำนวนเต็ม 1–%d", rule.Max)})
	}
	return CursorQuery{Cursor: q.Get("cursor"), Limit: limit}, nil
}

// intParam parses raw as an int in [lo, hi] (hi 0 = no upper bound); empty raw gives def.
func intParam(raw string, def, lo, hi int) (int, bool) {
	if raw == "" {
		return def, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lo || (hi > 0 && n > hi) {
		return 0, false
	}
	return n, true
}
