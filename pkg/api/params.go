package api

import (
	"context"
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

// resolve loads the logged-in user's resource named by the :uid path
// parameter with get: 400 if :uid is malformed (pathUID), 404 "<resource>
// not found" if get returns store.ErrNotFound, 500 for any other error. On
// failure a response has been written and ok is false.
func resolve[T any](c *gin.Context, resource string, get func(ctx context.Context, userUID string, uid common_type.UID) (T, error)) (T, bool) {
	var zero T
	uid, ok := pathUID(c)
	if !ok {
		return zero, false
	}
	v, err := get(c.Request.Context(), sessionUserUID(c), uid)
	if err != nil {
		writeError(c, err, resource)
		return zero, false
	}
	return v, true
}
