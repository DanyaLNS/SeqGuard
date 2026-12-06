package httpapi

import (
	"context"
	"errors"
	"net/http"

	"example.com/activitylab/backend/internal/scenarios"
	"github.com/gin-gonic/gin"
)

type RunStore interface {
	Start(context.Context, scenarios.Start) (scenarios.Run, error)
	Finish(context.Context, string, bool) (scenarios.Report, error)
}

// WithRuns adds the experimental control endpoints, outside the activity journal.
func WithRuns(store RunStore) func(*gin.Engine) {
	return func(router *gin.Engine) {
		router.GET("/api/scenarios", func(c *gin.Context) {
			c.JSON(http.StatusOK, scenarios.Tasks())
		})
		router.POST("/api/runs", func(c *gin.Context) {
			var request scenarios.Start
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
			if c.ShouldBindJSON(&request) != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid run request"})
				return
			}
			run, err := store.Start(c.Request.Context(), request)
			if err != nil {
				writeRunError(c, err)
				return
			}
			c.JSON(http.StatusCreated, run)
		})
		router.POST("/api/runs/:id/finish", func(c *gin.Context) {
			var request struct {
				Finished *bool `json:"finished"`
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
			if c.ShouldBindJSON(&request) != nil || request.Finished == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "finished is required"})
				return
			}
			report, err := store.Finish(c.Request.Context(), c.Param("id"), *request.Finished)
			if err != nil {
				writeRunError(c, err)
				return
			}
			c.JSON(http.StatusOK, report)
		})
	}
}

func writeRunError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, scenarios.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, scenarios.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "run storage unavailable"})
	}
}
