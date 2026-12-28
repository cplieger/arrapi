package detect

import (
	"context"
	"errors"
	"net/http"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
)

// Check runs Info's detection and returns its failure as CheckFailure does.
func (s *Session[E]) Check(ctx context.Context) (*transport.Detection, error) {
	d, err := s.Info(ctx)
	if err != nil {
		return nil, CheckFailure(ctx, err)
	}
	return d, nil
}

// CheckFailure is a connection check's error for err, a failure of transport.New or of
// the check's detection: ctx's own error once the caller canceled it, since the check did
// not finish; err itself when New refused two options given together, a fault of the
// caller's code that no CheckReason names; else a *arrapi.CheckError wrapping err.
func CheckFailure(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	if transport.IsOptionConflict(err) {
		return err
	}
	return &arrapi.CheckError{Err: err, Reason: classify(err)}
}

// classify takes the first matching row: a *ServerChangedError can wrap a
// *StatusError, so it is matched first.
func classify(err error) arrapi.CheckReason {
	if transport.IsKeyInvalid(err) {
		return arrapi.CheckKey
	}
	if ue, ok := errors.AsType[*arrapi.UnsupportedAPIError](err); ok {
		switch ue.Reason {
		case arrapi.ReasonWrongApp:
			return arrapi.CheckWrongApp
		case arrapi.ReasonDamagedAnswer:
			return arrapi.CheckServer
		case arrapi.ReasonNotAPI:
			return arrapi.CheckNotArrAPI
		default:
			return arrapi.CheckUnsupported
		}
	}
	if transport.IsBodyRead(err) {
		return arrapi.CheckServer
	}
	if _, ok := errors.AsType[*arrapi.ServerChangedError](err); ok {
		return arrapi.CheckServer
	}
	if se, ok := errors.AsType[*arrapi.StatusError](err); ok {
		switch se.Code {
		case http.StatusUnauthorized, http.StatusForbidden:
			return arrapi.CheckKey
		case http.StatusNotFound:
			return arrapi.CheckBasePath
		case http.StatusBadRequest:
			return arrapi.CheckURL
		default:
			return arrapi.CheckServer
		}
	}
	return arrapi.CheckURL
}
