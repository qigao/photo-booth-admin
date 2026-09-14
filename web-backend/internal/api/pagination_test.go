package api

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestBoundedPageQueryUsesEndpointDefaultsAndCaps(t *testing.T) {
	for _, test := range []struct {
		query        string
		wantPage     int
		wantPageSize int
	}{
		{"", 1, 20},
		{"?page=2&page_size=50", 2, 50},
		{"?page=0&page_size=0", 1, 20},
		{"?page=-2&page_size=101", 1, 20},
	} {
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = httptest.NewRequest("GET", "/items"+test.query, nil)
		page, pageSize := boundedPageQuery(context, 20, 100)
		assert.Equal(t, test.wantPage, page)
		assert.Equal(t, test.wantPageSize, pageSize)
	}
}

func TestPaginationPagesUsesCeilingDivision(t *testing.T) {
	assert.Equal(t, 0, paginationPages(0, 20))
	assert.Equal(t, 1, paginationPages(1, 20))
	assert.Equal(t, 3, paginationPages(41, 20))
}
