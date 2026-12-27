package oidc

import (
	"context"
	"time"
)

// SetSleep replaces how v waits between the tries of a fetch, so that a test sees the waits without sitting them out.
// It is called before v is used.
func SetSleep(v *Verifier, sleep func(context.Context, time.Duration) error) { v.sleep = sleep }

// SignatureCause is the cause that v reports for a failure of go-oidc to verify a signature.
func SignatureCause(err error) error { return signatureCause(err) }
