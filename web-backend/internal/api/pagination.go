package api

import (
	"strconv"

	"github.com/gin-gonic/gin"
)

func boundedPageQuery(c *gin.Context, defaultSize, maximumSize int) (int, int) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		page = 1
	}
	pageSize, err := strconv.Atoi(c.DefaultQuery("page_size", strconv.Itoa(defaultSize)))
	if err != nil || pageSize < 1 || pageSize > maximumSize {
		pageSize = defaultSize
	}
	return page, pageSize
}

func boundedNamedPageQuery(c *gin.Context, name string, defaultSize, maximumSize int) (int, int) {
	page, err := strconv.Atoi(c.DefaultQuery(name+"_page", "1"))
	if err != nil || page < 1 {
		page = 1
	}
	pageSize, err := strconv.Atoi(c.DefaultQuery(name+"_page_size", strconv.Itoa(defaultSize)))
	if err != nil || pageSize < 1 || pageSize > maximumSize {
		pageSize = defaultSize
	}
	return page, pageSize
}

func paginationPages(total int64, pageSize int) int {
	if total <= 0 || pageSize <= 0 {
		return 0
	}
	return int((total + int64(pageSize) - 1) / int64(pageSize))
}
