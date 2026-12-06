package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"example.com/activitylab/backend/internal/operations"
	"github.com/gin-gonic/gin"
)

func New(shutdown context.Context, ping func(context.Context) error, frontendDir string, service operations.Service, configure ...func(*gin.Engine)) http.Handler {
	router := gin.New()
	router.Use(gin.Recovery())
	router.RedirectTrailingSlash = false
	registerObjects(router, service)
	router.GET("/api/ws", objectSocket(shutdown, service))

	router.GET("/api/health/live", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "live"})
	})
	router.GET("/api/health/ready", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
		defer cancel()
		if err := ping(ctx); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})

	if frontendDir != "" {
		router.StaticFile("/", filepath.Join(frontendDir, "index.html"))
		router.Static("/assets", filepath.Join(frontendDir, "assets"))
	}

	for _, setup := range configure {
		setup(router)
	}

	router.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		if path == "/api" || strings.HasPrefix(path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		c.Status(http.StatusNotFound)
	})
	return router
}
