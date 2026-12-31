//go:build !jetkvm_openwrt

package kvm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/hidrpc"
)

func (h RPCHandler) role() APIRole {
	if h.Role == "" {
		return APIRoleAdmin
	}
	return h.Role
}

type APIPointer struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type APIActivity struct {
	Token    string      `json:"token"`
	Client   string      `json:"client"`
	Action   string      `json:"action"`
	Pointer  *APIPointer `json:"pointer,omitempty"`
	Click    bool        `json:"click,omitempty"`
	DragFrom *APIPointer `json:"dragFrom,omitempty"`
}

const (
	apiHumanInputHold       = 5 * time.Second
	apiPointerEventInterval = 50 * time.Millisecond
	apiAbsMouseMax          = 32767

	apiErrHumanInput = -32005
)

var (
	apiAccessMu     sync.Mutex
	apiLastUsed     = map[string]time.Time{}
	lastHumanInput  atomic.Pointer[time.Time]
	lastAPIPointer  atomic.Pointer[time.Time]
	personControlBy atomic.Pointer[Session]
	apiSaveConfig   = SaveConfig
	apiNow          = time.Now
)

func personHasControl() bool {
	holder := personControlBy.Load()
	return holder != nil && holder.acceptsInput()
}

func rpcSetPersonControl(session *Session, held bool) error {
	sessionSwitchMu.Lock()
	defer sessionSwitchMu.Unlock()
	if session == nil || session != currentSession || !session.acceptsInput() {
		return context.Canceled
	}
	if held {
		personControlBy.Store(session)
	} else {
		personControlBy.Store(nil)
	}
	apiLogger.Info().Bool("held", held).Msg("person control changed")
	announceAPIAccessState()
	return nil
}

func releasePersonControl(session *Session) {
	personControlBy.CompareAndSwap(session, nil)
}

func recordHumanInput() {
	now := apiNow()
	lastHumanInput.Store(&now)
}

func recordHumanMouseMove() {
	if last := lastHumanInput.Load(); last != nil && apiNow().Sub(*last) < apiHumanInputHold {
		recordHumanInput()
	}
}

func recordHumanMouseReport(buttons uint8) {
	if buttons != 0 {
		recordHumanInput()
		return
	}
	recordHumanMouseMove()
}

func rpcIsMouseMove(method string, params map[string]any) bool {
	if method != "absMouseReport" && method != "relMouseReport" {
		return false
	}
	buttons, _ := params["buttons"].(float64)
	return buttons == 0
}

func reportAPIActivity(token *APIToken, action string, pointer *APIPointer, click bool) {
	sendAPIActivity(APIActivity{Token: token.Name, Client: token.Client, Action: action, Pointer: pointer, Click: click})
}

func reportAPIDrag(token *APIToken, action string, from, to *APIPointer) {
	sendAPIActivity(APIActivity{Token: token.Name, Client: token.Client, Action: action, Pointer: to, Click: true, DragFrom: from})
}

func sendAPIActivity(activity APIActivity) {
	session := currentSession
	if session == nil {
		return
	}
	if activity.Pointer != nil && !activity.Click {
		now := time.Now()
		if last := lastAPIPointer.Load(); last != nil && now.Sub(*last) < apiPointerEventInterval {
			return
		}
		lastAPIPointer.Store(&now)
	}
	writeJSONRPCEvent("apiActivity", activity, session)
}

func apiInputActivity(method string, params map[string]any) (string, *APIPointer, bool) {
	switch method {
	case "absMouseReport":
		x, _ := params["x"].(float64)
		y, _ := params["y"].(float64)
		buttons, _ := params["buttons"].(float64)
		pointer := &APIPointer{X: x / apiAbsMouseMax, Y: y / apiAbsMouseMax}
		if buttons != 0 {
			return "Pressed a mouse button", pointer, true
		}
		return "Moved the pointer", pointer, false
	case "relMouseReport":
		return "Moved the mouse", nil, false
	case "wheelReport":
		return "Scrolled", nil, false
	case "wakeHost":
		return "Sent a wake signal", nil, false
	default:
		return "Pressed keys", nil, false
	}
}

func announceAPIAccessState() {
	writeJSONRPCEvent("apiAccessState", map[string]bool{"enabled": config.APIAccess.Enabled, "personControl": personHasControl()}, currentSession)
}

func apiPersonControlError() *apiError {
	if !personHasControl() {
		return nil
	}
	return &apiError{Status: http.StatusConflict, Code: apiErrHumanInput, Message: "A person has control of the keyboard and mouse. Wait and try again. Calls work again after that person selects Resume."}
}

func apiInputError(token *APIToken) *apiError {
	if apiErr := apiAccessError(token); apiErr != nil {
		return apiErr
	}
	if apiErr := apiPersonControlError(); apiErr != nil {
		return apiErr
	}
	if last := lastHumanInput.Load(); last != nil && apiNow().Sub(*last) < apiHumanInputHold {
		return &apiError{Status: http.StatusConflict, Code: apiErrHumanInput, Message: "A person is using the keyboard or mouse. Wait 5 seconds and try again."}
	}
	return nil
}

func executeTokenKeyboardMacro(token *APIToken, macro []hidrpc.KeyboardMacroStep) error {
	run := tryRegisterKeyboardMacro()
	if run == nil {
		return &apiError{Status: http.StatusConflict, Code: apiErrHumanInput, Message: "The keyboard is in use. Wait a few seconds and try again."}
	}
	run.allowed = func() error {
		if apiErr := apiInputError(token); apiErr != nil {
			return apiErr
		}
		return nil
	}
	return run.execute(nil, macro)
}

func callAPIMethod(token *APIToken, method string, params map[string]any) (any, *apiError) {
	handler, ok := rpcHandlers[method]
	if !ok {
		return nil, &apiError{Status: http.StatusOK, Code: -32601, Message: "Method not found"}
	}
	if need := handler.role(); !token.Role.allows(need) {
		if need == APIRoleWebUI {
			return nil, &apiError{Status: http.StatusForbidden, Code: apiErrForbidden, Message: fmt.Sprintf("The method %s works only in the JetKVM web UI.", method)}
		}
		return nil, &apiError{Status: http.StatusForbidden, Code: apiErrForbidden, Message: fmt.Sprintf("The method %s needs the %s role. The token %q has the %s role.", method, need, token.Name, token.Role)}
	}
	if handler.Input {
		if apiErr := apiInputError(token); apiErr != nil {
			return nil, apiErr
		}
	}

	scopedLogger := apiLogger.With().Str("token", token.Name).Str("method", method).Logger()
	result, err := callRPCHandler(scopedLogger, handler, params, nil, token)
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("API call failed")
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			return nil, apiErr
		}
		return nil, &apiError{Status: http.StatusOK, Code: -32603, Message: "Internal error", Data: err.Error()}
	}
	scopedLogger.Debug().Msg("API call")
	if handler.Input {
		action, pointer, click := apiInputActivity(method, params)
		reportAPIActivity(token, action, pointer, click)
	}
	return result, nil
}
