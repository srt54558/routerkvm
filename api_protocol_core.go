package kvm

// Appliance wire envelopes and protocol negotiation shared by both profiles.
import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"net/http"
	"slices"
	"strconv"
)

const apiMaxBodyBytes = 1 << 20

func writeAPIError(c *gin.Context, id any, e *apiError) {
	body := gin.H{"code": e.Code, "message": e.Message}
	if e.Data != "" {
		body["data"] = e.Data
	}
	if e.Status == http.StatusUnauthorized {
		c.Header("WWW-Authenticate", "Bearer")
	}
	c.AbortWithStatusJSON(e.Status, gin.H{"jsonrpc": "2.0", "id": id, "error": body})
}

var mcpProtocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

type mcpRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type mcpContent struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type mcpResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

func mcpText(text string) *mcpResult {
	return &mcpResult{Content: []mcpContent{{Type: "text", Text: text}}}
}

func serveMCPProtocol(c *gin.Context, request mcpRequest, name, title, versionName, instructions string, list func() []gin.H, call func(json.RawMessage) (*mcpResult, *apiError)) {
	if len(request.ID) == 0 || string(request.ID) == "null" {
		c.Status(http.StatusAccepted)
		return
	}

	var result any
	switch request.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(request.Params, &params)
		version := mcpProtocolVersions[0]
		if slices.Contains(mcpProtocolVersions, params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		result = gin.H{
			"protocolVersion": version,
			"capabilities":    gin.H{"tools": gin.H{}},
			"serverInfo":      gin.H{"name": name, "title": title, "version": versionName},
			"instructions":    instructions,
		}
	case "ping":
		result = gin.H{}
	case "tools/list":
		result = gin.H{"tools": list()}
	case "tools/call":
		toolResult, apiErr := call(request.Params)
		if apiErr != nil {
			c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": request.ID, "error": gin.H{"code": apiErr.Code, "message": apiErr.Message}})
			return
		}
		result = toolResult
	default:
		c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": request.ID, "error": gin.H{"code": -32601, "message": "Method not found: " + strconv.Quote(request.Method)}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": request.ID, "result": result})
}
