package httpx

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func get(query string) *http.Request {
	return httptest.NewRequest(http.MethodGet, "/v1/x?"+query, nil)
}

func TestParsePage(t *testing.T) {
	rule := PageRule{Default: 9, Max: 50}
	tests := []struct {
		query string
		want  PageQuery
	}{
		{"", PageQuery{Page: 1, PageSize: 9}},
		{"page=3&pageSize=20", PageQuery{Page: 3, PageSize: 20}},
		{"pageSize=50", PageQuery{Page: 1, PageSize: 50}},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			got, err := ParsePage(get(tt.query), rule)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParsePage_defaultRule(t *testing.T) {
	got, err := ParsePage(get(""), DefaultPageRule)
	require.NoError(t, err)
	assert.Equal(t, PageQuery{Page: 1, PageSize: 20}, got, "API_SPEC §2: default 20")
	_, err = ParsePage(get("pageSize=101"), DefaultPageRule)
	assert.Error(t, err, "API_SPEC §2: max 100")
}

func TestParsePage_invalid(t *testing.T) {
	rule := PageRule{Default: 9, Max: 50}
	for _, q := range []string{"page=0", "page=-1", "page=x", "pageSize=0", "pageSize=51", "pageSize=1.5", "page=99999999999999999999"} {
		t.Run(q, func(t *testing.T) {
			_, err := ParsePage(get(q), rule)
			ae := requireAppErr(t, err, http.StatusUnprocessableEntity, "validation_failed")
			assert.Len(t, ae.Fields, 1)
		})
	}
}

func TestPageQuery_Offset(t *testing.T) {
	assert.Equal(t, 0, PageQuery{Page: 1, PageSize: 20}.Offset())
	assert.Equal(t, 40, PageQuery{Page: 3, PageSize: 20}.Offset())
}

func TestNewPagePagination(t *testing.T) {
	assert.Equal(t, PagePagination{Page: 1, PageSize: 20, Total: 0, TotalPages: 0}, NewPagePagination(PageQuery{Page: 1, PageSize: 20}, 0))
	assert.Equal(t, 1, NewPagePagination(PageQuery{Page: 1, PageSize: 20}, 20).TotalPages)
	assert.Equal(t, 2, NewPagePagination(PageQuery{Page: 1, PageSize: 20}, 21).TotalPages)
}

func TestParseCursor(t *testing.T) {
	rule := CursorRule{Default: 30, Max: 100}

	got, err := ParseCursor(get(""), rule)
	require.NoError(t, err)
	assert.Equal(t, CursorQuery{Cursor: "", Limit: 30}, got)

	got, err = ParseCursor(get("cursor=abc&limit=10"), rule)
	require.NoError(t, err)
	assert.Equal(t, CursorQuery{Cursor: "abc", Limit: 10}, got)

	_, err = ParseCursor(get("limit=101"), rule)
	_ = requireAppErr(t, err, http.StatusUnprocessableEntity, "validation_failed")
}

func TestRequestID_ctx(t *testing.T) {
	r := get("")
	assert.Empty(t, RequestID(r.Context()))
	assert.Equal(t, "req_1", RequestID(WithRequestID(r.Context(), "req_1")))
}
