package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"example.com/activitylab/backend/internal/objects"
	"github.com/gin-gonic/gin"
)

func registerObjects(router *gin.Engine, service *objects.Service) {
	router.GET("/api/objects/:id", func(c *gin.Context) {
		object, err := service.Get(c.Request.Context(), bearerToken(c), c.Param("id"))
		writeObject(c, object, err)
	})
	router.PATCH("/api/objects/:id", func(c *gin.Context) {
		var change struct {
			State           string `json:"state"`
			ExpectedVersion int64  `json:"expectedVersion"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		if err := c.ShouldBindJSON(&change); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
			return
		}
		object, err := service.Update(c.Request.Context(), bearerToken(c), c.Param("id"), change.State, change.ExpectedVersion)
		writeObject(c, object, err)
	})
}

func bearerToken(c *gin.Context) string {
	scheme, token, _ := strings.Cut(c.GetHeader("Authorization"), " ")
	if strings.EqualFold(scheme, "Bearer") {
		return token
	}
	return ""
}

func writeObject(c *gin.Context, object objects.Object, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, object)
	case errors.Is(err, objects.ErrUnauthenticated):
		c.Header("WWW-Authenticate", "Bearer")
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
	case errors.Is(err, objects.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, objects.ErrInvalidChange):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, objects.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, objects.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
	}
}
