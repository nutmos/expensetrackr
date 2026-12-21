package api

import (
	"net/http"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/category"

	"github.com/gin-gonic/gin"
)

func (s *Server) registerCategoryRoutes(api *gin.RouterGroup) {
	api.POST("/categories", s.createCategory)
	api.GET("/categories", s.listCategories)
	api.GET("/categories/:uid", s.getCategory)
	api.PUT("/categories/:uid", s.replaceCategory)
	api.DELETE("/categories/:uid", s.deleteCategory)
}

// sessionUserUID is the uid of the logged-in user. Categories, transactions
// and balances are per user: every owned-data route is scoped to it.
// requireAuth guarantees a user on these routes; "" would match no rows.
func sessionUserUID(c *gin.Context) string {
	u, _ := currentUser(c)
	return u.UID.String()
}

// resolveCategory looks up /api/categories/:uid (400 malformed, 404 unknown).
func (s *Server) resolveCategory(c *gin.Context) (category.Category, bool) {
	uid, ok := pathUID(c)
	if !ok {
		return category.Category{}, false
	}
	cat, err := s.Store.GetCategoryByUID(c.Request.Context(), sessionUserUID(c), uid)
	if err != nil {
		writeCategoryError(c, err)
		return category.Category{}, false
	}
	return cat, true
}

// defaultBudgetCurrency fills in the user's base currency as the currency
// of a budget sent without one (issue #250).
func defaultBudgetCurrency(c *gin.Context, in *category.Input) {
	if strings.TrimSpace(string(in.Budget)) == "" || strings.TrimSpace(in.BudgetCurrency) != "" {
		return
	}
	u, _ := currentUser(c)
	in.BudgetCurrency = u.Preferences.WithDefaults().BaseCurrency
}

func (s *Server) createCategory(c *gin.Context) {
	var in category.Input
	if !decodeBody(c, &in, true) {
		return
	}
	defaultBudgetCurrency(c, &in)
	cat, err := in.Validate()
	if err != nil {
		writeCategoryError(c, err)
		return
	}
	if err := s.Store.CreateCategory(c.Request.Context(), sessionUserUID(c), &cat); err != nil {
		writeCategoryError(c, err)
		return
	}
	c.Header("Location", "/api/categories/"+string(cat.UID))
	c.JSON(http.StatusCreated, cat)
}

func (s *Server) listCategories(c *gin.Context) {
	var typ category.Type
	if raw := strings.TrimSpace(c.Query("type")); raw != "" {
		t, ok := category.ParseType(raw)
		if !ok {
			c.JSON(http.StatusBadRequest, errorBody{Error: "invalid query parameters",
				Fields: map[string]string{"type": "must be one of: expense, income"}})
			return
		}
		typ = t
	}
	items, err := s.Store.ListCategories(c.Request.Context(), sessionUserUID(c), typ)
	if err != nil {
		internalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"categories": items, "count": len(items)})
}

func (s *Server) getCategory(c *gin.Context) {
	if cat, ok := s.resolveCategory(c); ok {
		c.JSON(http.StatusOK, cat)
	}
}

// replaceCategory handles PUT (full replace; omitted description clears it).
func (s *Server) replaceCategory(c *gin.Context) {
	cur, ok := s.resolveCategory(c)
	if !ok {
		return
	}
	var in category.Input
	if !decodeBody(c, &in, true) {
		return
	}
	defaultBudgetCurrency(c, &in)
	next, err := in.Validate()
	if err != nil {
		writeCategoryError(c, err)
		return
	}
	updated, err := s.Store.UpdateCategory(c.Request.Context(), sessionUserUID(c), cur.UID, func(category.Category) (category.Category, error) {
		return next, nil
	})
	if err != nil {
		writeCategoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, updated)
}

// deleteCategory handles DELETE; 409 if any transaction references it.
func (s *Server) deleteCategory(c *gin.Context) {
	cur, ok := s.resolveCategory(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteCategory(c.Request.Context(), sessionUserUID(c), cur.UID); err != nil {
		writeCategoryError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
