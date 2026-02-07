package v1

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// sseEventSender writes AgentEvent protos as SSE lines to an http.ResponseWriter.
type sseEventSender struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

func (s *sseEventSender) Send(msg *agentspb.AgentEvent) error {
	data, err := protojson.MarshalOptions{UseProtoNames: false, EmitUnpopulated: false}.Marshal(msg)
	if err != nil {
		logger.WithFields("event_type", msg.GetType(), "error", err.Error()).
			Error("sse_sender: failed to marshal event")
		return err
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", msg.GetType(), data); err != nil {
		logger.WithFields("event_type", msg.GetType(), "error", err.Error()).
			Error("sse_sender: failed to write event")
		return err
	}
	s.flusher.Flush()
	logger.WithFields("event_type", msg.GetType(), "session_id", msg.GetSessionId()).
		Debug("sse_sender: event sent and flushed")
	return nil
}

// handleRunTurnStreamGateway handles the SSE streaming endpoint when invoked
// via grpc-gateway's HandlePath override. grpc-gateway's in-process transport
// does not support server-streaming RPCs, so this handler serves SSE directly.
func (s *Server) handleRunTurnStreamGateway(w http.ResponseWriter, r *http.Request, pathParams map[string]string) {
	sessionID := pathParams["session_id"]
	logger.WithFields("session_id", sessionID).Info("handleRunTurnStreamGateway: request received")

	// Parse JSON body
	var body struct {
		TenantID        string `json:"tenant_id"`
		UserInput       string `json:"user_input"`
		EnableStreaming bool   `json:"enable_streaming"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		logger.WithFields("session_id", sessionID, "error", err.Error()).
			Error("handleRunTurnStreamGateway: failed to decode request body")
		http.Error(w, `{"error":{"code":"invalid_argument","message":"invalid JSON body"}}`, http.StatusBadRequest)
		return
	}

	logger.WithFields("session_id", sessionID, "tenant_id", body.TenantID, "enable_streaming", body.EnableStreaming).
		Debug("handleRunTurnStreamGateway: request parsed")

	// Build Connect-style request so we can reuse runTurnStreamInternal
	protoReq := &agentspb.RunTurnStreamRequest{
		TenantId:        body.TenantID,
		SessionId:       sessionID,
		UserInput:       body.UserInput,
		EnableStreaming: body.EnableStreaming,
	}
	connectReq := &connect.Request[agentspb.RunTurnStreamRequest]{Msg: protoReq}

	// Set up SSE response
	flusher, ok := w.(http.Flusher)
	if !ok {
		logger.WithFields("session_id", sessionID).Error("handleRunTurnStreamGateway: streaming not supported")
		http.Error(w, `{"error":{"code":"internal","message":"streaming not supported"}}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	logger.WithFields("session_id", sessionID).Info("handleRunTurnStreamGateway: SSE headers sent, starting stream")

	sender := &sseEventSender{w: w, flusher: flusher}

	if err := s.runTurnStreamInternal(r.Context(), connectReq, sender); err != nil {
		logger.WithFields("session_id", sessionID, "error", err.Error()).
			Error("handleRunTurnStreamGateway: runTurnStreamInternal failed")
		// If headers already sent we can only log; otherwise write error
		errData, _ := json.Marshal(map[string]interface{}{
			"error": map[string]string{
				"code":    "internal",
				"message": err.Error(),
			},
		})
		fmt.Fprintf(w, "event: error\ndata: %s\n\n", errData)
		flusher.Flush()
	} else {
		logger.WithFields("session_id", sessionID).Info("handleRunTurnStreamGateway: stream completed successfully")
	}
}

// handleSubscribeSessionEvents streams events from an already-running session
// as SSE. This allows UI clients that navigate away and return to catch up on
// events emitted while they were disconnected. The emitter replays all buffered
// events from the current turn, then continues streaming live events.
func (s *Server) handleSubscribeSessionEvents(w http.ResponseWriter, r *http.Request, pathParams map[string]string) {
	sessionID := pathParams["session_id"]
	if sessionID == "" {
		http.Error(w, `{"error":"session_id is required"}`, http.StatusBadRequest)
		return
	}

	if s.sessionMgr == nil {
		http.Error(w, `{"error":"agent session manager not initialized"}`, http.StatusServiceUnavailable)
		return
	}

	eventCh, doneCh, ok := s.sessionMgr.SubscribeToSession(sessionID, 128)
	if !ok {
		// Session is not running — return 204 so the frontend knows there's nothing to stream
		w.WriteHeader(http.StatusNoContent)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, `{"error":"streaming not supported"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	sender := &sseEventSender{w: w, flusher: flusher}

	for {
		select {
		case <-r.Context().Done():
			return
		case event, chanOk := <-eventCh:
			if !chanOk {
				return
			}
			protoEvent := runtimeEventToProto(&event)
			if err := sender.Send(protoEvent); err != nil {
				logger.WithFields("session_id", sessionID, "error", err.Error()).
					Debug("subscribe_sse: send failed, client likely disconnected")
				return
			}
			if event.Type == agentrt.EventSessionEnd || event.Type == agentrt.EventSessionError {
				return
			}
		case <-doneCh:
			// Drain remaining events
			for {
				select {
				case event := <-eventCh:
					protoEvent := runtimeEventToProto(&event)
					_ = sender.Send(protoEvent)
				default:
					return
				}
			}
		}
	}
}

// handleSandboxLogsSSE streams container logs as SSE events.
func (s *Server) handleSandboxLogsSSE(w http.ResponseWriter, r *http.Request, pathParams map[string]string) {
	sessionID := pathParams["session_id"]
	if sessionID == "" {
		http.Error(w, `{"error":"session_id is required"}`, http.StatusBadRequest)
		return
	}

	if s.sandboxMgr == nil {
		http.Error(w, `{"error":"sandbox feature is not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, `{"error":"streaming not supported"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	rc, err := s.sandboxMgr.Logs(r.Context(), sessionID, sandbox.LogsOptions{
		Follow:     true,
		Tail:       100,
		Timestamps: true,
	})
	if err != nil {
		errData, _ := json.Marshal(map[string]string{"error": err.Error()})
		fmt.Fprintf(w, "event: error\ndata: %s\n\n", errData)
		flusher.Flush()
		return
	}
	defer rc.Close()

	scanner := bufio.NewScanner(rc)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		select {
		case <-r.Context().Done():
			return
		default:
		}

		line := scanner.Text()
		data, _ := json.Marshal(map[string]string{"line": line})
		fmt.Fprintf(w, "event: log\ndata: %s\n\n", data)
		flusher.Flush()
	}

	if err := scanner.Err(); err != nil {
		logger.WithFields("session_id", sessionID, "error", err.Error()).
			Debug("sandbox_logs_sse: scanner error")
	}
}

// handleSandboxStatsSSE streams container stats as SSE events every 2 seconds.
func (s *Server) handleSandboxStatsSSE(w http.ResponseWriter, r *http.Request, pathParams map[string]string) {
	sessionID := pathParams["session_id"]
	if sessionID == "" {
		http.Error(w, `{"error":"session_id is required"}`, http.StatusBadRequest)
		return
	}

	if s.sandboxMgr == nil {
		http.Error(w, `{"error":"sandbox feature is not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, `{"error":"streaming not supported"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	// Send an initial stats event immediately so the UI doesn't have to wait
	// for the first ticker interval before rendering data.
	if stats, err := s.sandboxMgr.Stats(r.Context(), sessionID); err == nil {
		data, _ := json.Marshal(stats)
		fmt.Fprintf(w, "event: stats\ndata: %s\n\n", data)
		flusher.Flush()
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			stats, err := s.sandboxMgr.Stats(r.Context(), sessionID)
			if err != nil {
				errData, _ := json.Marshal(map[string]string{"error": err.Error()})
				fmt.Fprintf(w, "event: error\ndata: %s\n\n", errData)
				flusher.Flush()
				return
			}

			data, _ := json.Marshal(stats)
			fmt.Fprintf(w, "event: stats\ndata: %s\n\n", data)
			flusher.Flush()
		}
	}
}

// handleCreateSandbox creates a new sandbox instance via REST.
func (s *Server) handleCreateSandbox(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	if s.sandboxMgr == nil {
		http.Error(w, `{"error":"sandbox feature is not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	var body struct {
		TenantID       string  `json:"tenant_id"`
		SessionID      string  `json:"session_id"`
		Image          string  `json:"image"`
		CPULimit       float64 `json:"cpu_limit"`
		MemoryMB       float64 `json:"memory_mb"`
		DiskMB         float64 `json:"disk_mb"`
		TimeoutSeconds float64 `json:"timeout_seconds"`
		NetworkMode    string  `json:"network_mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
		return
	}

	sessionID := body.SessionID
	if sessionID == "" {
		sessionID = "manual_" + uuid.New().String()
	}
	tenantID := body.TenantID

	cfg := sandbox.DefaultSandboxConfig()
	cfg.Enabled = true
	if body.Image != "" {
		cfg.Image = body.Image
	}
	if body.CPULimit > 0 && body.CPULimit <= 8 {
		cfg.CPULimit = body.CPULimit
	}
	if body.MemoryMB >= 64 && body.MemoryMB <= 8192 {
		cfg.MemoryMB = int64(body.MemoryMB)
	}
	if body.DiskMB >= 64 && body.DiskMB <= 10240 {
		cfg.DiskMB = int64(body.DiskMB)
	}
	if body.TimeoutSeconds >= 30 && body.TimeoutSeconds <= 3600 {
		cfg.TimeoutSeconds = int(body.TimeoutSeconds)
	}
	switch body.NetworkMode {
	case "deny", "whitelist", "allow":
		cfg.NetworkMode = body.NetworkMode
	}

	inst, err := s.sandboxMgr.GetOrCreate(r.Context(), sessionID, tenantID, cfg)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("handleCreateSandbox: failed to create sandbox")
		errResp, _ := json.Marshal(map[string]string{"error": err.Error()})
		http.Error(w, string(errResp), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"id":           inst.ID,
		"session_id":   sessionID,
		"tenant_id":    tenantID,
		"container_id": inst.ContainerID,
		"status":       string(inst.Status),
		"backend":      inst.Backend,
		"image":        inst.Config.Image,
		"created_at":   inst.CreatedAt.Format(time.RFC3339),
		"expires_at":   inst.ExpiresAt.Format(time.RFC3339),
	})
}

// handleCreateSandboxConnect handles CreateSandbox via ConnectRPC-style JSON.
// Request body uses camelCase keys (ConnectRPC JSON convention).
func (s *Server) handleCreateSandboxConnect(w http.ResponseWriter, r *http.Request) {
	if s.sandboxMgr == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]string{"code": "unavailable", "message": "sandbox feature is not enabled"})
		return
	}

	var body struct {
		TenantID       string  `json:"tenantId"`
		SessionID      string  `json:"sessionId"`
		Image          string  `json:"image"`
		CpuLimit       float64 `json:"cpuLimit"`
		MemoryMb       float64 `json:"memoryMb"`
		DiskMb         float64 `json:"diskMb"`
		TimeoutSeconds float64 `json:"timeoutSeconds"`
		NetworkMode    string  `json:"networkMode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"code": "invalid_argument", "message": "invalid JSON body"})
		return
	}

	sessionID := body.SessionID
	if sessionID == "" {
		sessionID = "manual_" + uuid.New().String()
	}
	tenantID := body.TenantID

	cfg := sandbox.DefaultSandboxConfig()
	cfg.Enabled = true
	if body.Image != "" {
		cfg.Image = body.Image
	}
	if body.CpuLimit > 0 && body.CpuLimit <= 8 {
		cfg.CPULimit = body.CpuLimit
	}
	if body.MemoryMb >= 64 && body.MemoryMb <= 8192 {
		cfg.MemoryMB = int64(body.MemoryMb)
	}
	if body.DiskMb >= 64 && body.DiskMb <= 10240 {
		cfg.DiskMB = int64(body.DiskMb)
	}
	if body.TimeoutSeconds >= 30 && body.TimeoutSeconds <= 3600 {
		cfg.TimeoutSeconds = int(body.TimeoutSeconds)
	}
	switch body.NetworkMode {
	case "deny", "whitelist", "allow":
		cfg.NetworkMode = body.NetworkMode
	}

	inst, err := s.sandboxMgr.GetOrCreate(r.Context(), sessionID, tenantID, cfg)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("handleCreateSandboxConnect: failed to create sandbox")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"code": "internal", "message": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"id":          inst.ID,
		"sessionId":   sessionID,
		"tenantId":    tenantID,
		"containerId": inst.ContainerID,
		"status":      string(inst.Status),
		"backend":     inst.Backend,
		"image":       inst.Config.Image,
		"createdAt":   inst.CreatedAt.Format(time.RFC3339),
		"expiresAt":   inst.ExpiresAt.Format(time.RFC3339),
	})
}

// HandleSandboxLogsHTTP wraps handleSandboxLogsSSE for direct HTTP handler registration
// (bypassing the /v1 grpc-gateway middleware chain that requires API keys).
func (s *Server) HandleSandboxLogsHTTP(w http.ResponseWriter, r *http.Request) {
	s.handleSandboxLogsSSE(w, r, mux.Vars(r))
}

// HandleSandboxStatsHTTP wraps handleSandboxStatsSSE for direct HTTP handler registration
// (bypassing the /v1 grpc-gateway middleware chain that requires API keys).
func (s *Server) HandleSandboxStatsHTTP(w http.ResponseWriter, r *http.Request) {
	s.handleSandboxStatsSSE(w, r, mux.Vars(r))
}
