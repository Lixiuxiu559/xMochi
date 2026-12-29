package core

import "fmt"

// Error is the stable coded error shape shared across layers.
type Error struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Offset  int64  `json:"offset,omitempty"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Path != "" {
		return fmt.Sprintf("%s at %s: %s", e.Code, e.Path, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func NewError(code, msg string) *Error { return &Error{Code: code, Message: msg} }
