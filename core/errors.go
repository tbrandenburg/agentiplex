package core

import "errors"

var (
	ErrNotFound           = errors.New("not found")
	ErrConflict           = errors.New("conflict")
	ErrInvalid            = errors.New("invalid request")
	ErrDisabled           = errors.New("command-backed ACP registration is not enabled by the daemon owner")
	ErrRegistrationDenied = errors.New("delegated registry operation not permitted")
	ErrRegistrationLimit  = errors.New("agent registration limit reached")
	ErrRegistrationBusy   = errors.New("cannot unregister agent with pending work or collection membership")
)
