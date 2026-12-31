//go:build !jetkvm_openwrt

package kvm

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
)

func handleAPIRPC(c *gin.Context) {
	var request JSONRPCRequest
	body := http.MaxBytesReader(c.Writer, c.Request.Body, apiMaxBodyBytes)
	decodeErr := json.NewDecoder(body).Decode(&request)

	token, apiErr := authenticateAPIToken(c.GetHeader("Authorization"))
	if apiErr != nil {
		writeAPIError(c, nil, apiErr)
		return
	}
	if decodeErr != nil || request.Method == "" {
		writeAPIError(c, nil, &apiError{Status: http.StatusBadRequest, Code: -32700, Message: "Send one JSON-RPC 2.0 request object with a method."})
		return
	}

	result, apiErr := callAPIMethod(token, request.Method, request.Params)
	if apiErr != nil {
		writeAPIError(c, request.ID, apiErr)
		return
	}
	c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": request.ID, "result": result})
}
