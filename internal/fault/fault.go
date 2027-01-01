// Package fault holds errors that are safe to show to the person using the app.
package fault

import "fmt"

type Error struct {
	Code  int               `json:"-"`
	Msg   string            `json:"error"`
	Extra map[string]string `json:"extra,omitempty"`
}

func (e *Error) Error() string { return e.Msg }

func New(code int, format string, a ...any) error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, a...)}
}
