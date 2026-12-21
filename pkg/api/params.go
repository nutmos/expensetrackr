package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/nutmos/expensetrackr/pkg/common_type"
)

// pathUID reads the :uid path parameter with common_type.ParseUID. Writes
// 400 and returns false if it is not a UUID.
func pathUID(c *gin.Context) (common_type.UID, bool) {
	uid, err := common_type.ParseUID(c.Param("uid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, errorBody{Error: "uid " + err.Error()})
		return "", false
	}
	return uid, true
}
