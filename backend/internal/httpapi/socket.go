package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"example.com/activitylab/backend/internal/operations"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type socketRequest struct {
	RequestID string          `json:"requestId"`
	Type      operations.Kind `json:"type"`
	Token     string          `json:"token"`
	Data      json.RawMessage `json:"data"`
}

type socketResponse struct {
	RequestID   string          `json:"requestId"`
	OperationID string          `json:"operationId"`
	Status      int             `json:"status"`
	Data        json.RawMessage `json:"data"`
}

func objectSocket(shutdown context.Context, service operations.Service) gin.HandlerFunc {
	upgrader := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	return func(c *gin.Context) {
		if !websocket.IsWebSocketUpgrade(c.Request) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "WebSocket upgrade required"})
			return
		}
		request := c.Request
		client, token := clientContext(request), bearerToken(request)
		conn, err := upgrader.Upgrade(c.Writer, request, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		ctx, cancel := context.WithCancel(request.Context())
		defer cancel()
		stop := context.AfterFunc(shutdown, func() {
			cancel()
			_ = conn.Close()
		})
		defer stop()

		sessionID := request.Header.Get(sessionHeader)
		if sessionID == "" {
			sessionID = request.URL.Query().Get("session")
		}
		openCtx, cancelOpen := context.WithTimeout(ctx, 10*time.Second)
		sessionID, err = service.Journal.Session(openCtx, sessionID)
		if err != nil {
			cancelOpen()
			if err == operations.ErrUnknownSession {
				closeSocket(conn, websocket.ClosePolicyViolation, "unknown session")
			} else {
				closeSocket(conn, websocket.CloseInternalServerErr, "operation unavailable")
			}
			return
		}
		connectionID, err := service.Journal.OpenSocket(openCtx, sessionID, client)
		cancelOpen()
		if err != nil {
			closeSocket(conn, websocket.CloseInternalServerErr, "operation unavailable")
			return
		}
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := conn.WriteJSON(gin.H{"sessionId": sessionID, "connectionId": connectionID}); err != nil {
			return
		}
		serveSocket(ctx, cancel, conn, service, sessionID, connectionID, token)
	}
}

func serveSocket(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, service operations.Service, sessionID, connectionID, token string) {
	var workers sync.WaitGroup
	var writer sync.Mutex
	slots := make(chan struct{}, 8)
	defer func() {
		cancel()
		_ = conn.Close()
		workers.Wait()
	}()
	conn.SetReadLimit(maxPayload)
	for {
		messageType, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var message socketRequest
		if messageType != websocket.TextMessage || json.Unmarshal(raw, &message) != nil ||
			message.RequestID == "" || (message.Type != operations.Read && message.Type != operations.Update) {
			closeSocket(conn, websocket.ClosePolicyViolation, "invalid operation envelope")
			return
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}

		registerCtx, cancelRegistration := context.WithTimeout(ctx, 10*time.Second)
		op, err := service.Begin(registerCtx, operations.Operation{
			SessionID: sessionID, ConnectionID: connectionID,
			Protocol: operations.WebSocket, Kind: message.Type, InputSize: len(message.Data),
		})
		cancelRegistration()
		if err != nil {
			closeSocket(conn, websocket.CloseInternalServerErr, "operation unavailable")
			return
		}
		workers.Go(func() {
			defer func() { <-slots }()
			var input operations.Input
			var inputErr error
			if json.Unmarshal(message.Data, &input) != nil || input.ID == "" {
				inputErr = operations.ErrInvalidJSON
			}
			credential := token
			if credential == "" {
				credential = message.Token
			}
			executeCtx, cancelExecution := context.WithTimeout(ctx, 10*time.Second)
			result, err := service.Execute(executeCtx, op, credential, input, inputErr)
			cancelExecution()
			if err != nil {
				cancel()
				closeSocket(conn, websocket.CloseInternalServerErr, "operation unavailable")
				_ = conn.Close()
				return
			}

			writer.Lock()
			defer writer.Unlock()
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteJSON(socketResponse{
				RequestID: message.RequestID, OperationID: op.ID, Status: result.Status, Data: result.Data,
			}); err != nil {
				_ = conn.Close()
			}
		})
	}
}

func closeSocket(conn *websocket.Conn, code int, message string) {
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, message), time.Now().Add(time.Second))
}
