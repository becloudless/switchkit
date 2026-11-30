// Package driver is what turns a board (its own API, see boards/<board>) into
// the common switchkit API of client/openapi.yaml.
//
// A board package implements client.StrictServerInterface (embedding
// Unimplemented for what it does not do) and registers itself with Register
// from an init function. Consumers never import a board package by name: they
// import driver/all (or only the boards they want), call Open or NewClient and
// talk the common API, so they carry no board specific code.
package driver

import (
	"errors"
	"fmt"
	"net"
	"net/http"

	"github.com/becloudless/switchkit/client"
)

// Error is a failure that maps to a `Problem` response of the common API.
type Error struct {
	Status  int
	Code    client.ProblemCode
	Message string
	Field   string
}

func (e *Error) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Code, e.Message, e.Field)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Problem is the wire form of the error.
func (e *Error) Problem() client.Problem {
	p := client.Problem{Code: e.Code, Message: e.Message}
	if e.Field != "" {
		p.Field = &e.Field
	}
	return p
}

// Unsupported is the `501` of an operation the board (or this driver) lacks.
func Unsupported(what string) *Error {
	return &Error{Status: http.StatusNotImplemented, Code: client.ProblemCodeUnsupportedFeature, Message: what + " is not supported by this board"}
}

// UnsupportedValue is the `422` of a value the board cannot apply.
func UnsupportedValue(field, format string, args ...any) *Error {
	return &Error{Status: http.StatusUnprocessableEntity, Code: client.ProblemCodeUnsupportedValue, Message: fmt.Sprintf(format, args...), Field: field}
}

// Invalid is the `400` of a malformed request.
func Invalid(field, format string, args ...any) *Error {
	return &Error{Status: http.StatusBadRequest, Code: client.ProblemCodeInvalidArgument, Message: fmt.Sprintf(format, args...), Field: field}
}

// NotFound is the `404` of an unknown port, VLAN or group.
func NotFound(format string, args ...any) *Error {
	return &Error{Status: http.StatusNotFound, Code: client.ProblemCodeNotFound, Message: fmt.Sprintf(format, args...)}
}

// Device is the `502` of a switch that failed or answered something unusable.
func Device(format string, args ...any) *Error {
	return &Error{Status: http.StatusBadGateway, Code: client.ProblemCodeDeviceError, Message: fmt.Sprintf(format, args...)}
}

// Unauthorized is the `401` of rejected credentials.
func Unauthorized(format string, args ...any) *Error {
	return &Error{Status: http.StatusUnauthorized, Code: client.ProblemCodeUnauthorized, Message: fmt.Sprintf(format, args...)}
}

// asError turns any error into an *Error: unknown errors are the switch's
// fault (`502`), network ones say it did not answer.
func asError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return &Error{Status: http.StatusBadGateway, Code: client.ProblemCodeDeviceUnreachable, Message: err.Error()}
	}
	return &Error{Status: http.StatusBadGateway, Code: client.ProblemCodeDeviceError, Message: err.Error()}
}
