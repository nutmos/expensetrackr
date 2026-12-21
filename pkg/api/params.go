package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/nutmos/expensetrackr/pkg/common_type"
)

// pathUID reads the :uid path parameter, normalises it with
// common_type.NormalizeUID and checks it is a canonical UUID (UID.Valid).
// Writes 400 and returns false if not.
func pathUID(c *gin.Context) (common_type.UID, bool) {
	uid := common_type.NormalizeUID(c.Param("uid"))
	if !uid.Valid() {
		c.JSON(http.StatusBadRequest, errorBody{Error: "uid must be a UUID (xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx)"})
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
