package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"

	"example.com/activitylab/backend/internal/operations"
	"github.com/gin-gonic/gin"
)

const (
	sessionHeader   = "X-Session-ID"
	operationHeader = "X-Operation-ID"
	maxPayload      = 64 << 10
)

func registerObjects(router *gin.Engine, service operations.Service) {
	router.GET("/api/objects/:id", objectHandler(service, operations.Read))
	router.PATCH("/api/objects/:id", objectHandler(service, operations.Update))
}

func objectHandler(service operations.Service, kind operations.Kind) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		c.Header("Cache-Control", "no-store")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxPayload)
		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			status := http.StatusBadRequest
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				status = http.StatusRequestEntityTooLarge
			}
			c.JSON(status, gin.H{"error": "could not read request body"})
			return
		}

		session, err := service.Journal.Session(ctx, c.GetHeader(sessionHeader))
		if err != nil {
			writeJournalError(c, err)
			return
		}
		c.Header(sessionHeader, session)
		client := clientContext(c.Request)
		op, err := service.Begin(ctx, operations.Operation{
			SessionID: session, Protocol: operations.HTTP, Kind: kind, Client: &client, InputSize: len(raw),
		})
		if err != nil {
			writeJournalError(c, err)
			return
		}
		c.Header(operationHeader, op.ID)

		var input operations.Input
		var inputErr error
		if kind == operations.Update && json.Unmarshal(raw, &input) != nil {
			inputErr = operations.ErrInvalidJSON
		}
		input.ID = c.Param("id")
		result, err := service.Execute(ctx, op, bearerToken(c.Request), input, inputErr)
		if err != nil {
			writeJournalError(c, err)
			return
		}
		if result.Status == http.StatusUnauthorized {
			c.Header("WWW-Authenticate", "Bearer")
		}
		c.Data(result.Status, "application/json; charset=utf-8", result.Data)
	}
}

func bearerToken(request *http.Request) string {
	scheme, token, _ := strings.Cut(request.Header.Get("Authorization"), " ")
	if strings.EqualFold(scheme, "Bearer") {
		return token
	}
	return ""
}

func clientContext(request *http.Request) operations.ClientContext {
	peer, _, _ := net.SplitHostPort(request.RemoteAddr)
	var sourceIP string
	if ip := net.ParseIP(peer); ip != nil {
		sourceIP = ip.String()
	}
	contentType, _, _ := mime.ParseMediaType(request.Header.Get("Content-Type"))
	return operations.ClientContext{
		SourceIP:         sourceIP,
		UserAgentPresent: request.Header.Get("User-Agent") != "",
		JSONContent:      contentType == "application/json",
		OriginPresent:    request.Header.Get("Origin") != "",
	}
}

func writeJournalError(c *gin.Context, err error) {
	if errors.Is(err, operations.ErrUnknownSession) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown session"})
		return
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "operation unavailable"})
}
