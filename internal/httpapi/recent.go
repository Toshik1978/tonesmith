package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/settings"
)

// givesLastingAccess reports whether request is an administrator's change that could give somebody a lasting way in: a
// session alone, perhaps a stolen one, must not be enough for it. Disabling an account and ending its sessions are
// none,
// so that an administrator can react at once.
func givesLastingAccess(request any) bool {
	switch request := request.(type) {
	case gen.AdminIssueResetLinkRequestObject, gen.AdminRemoveAuthenticatorRequestObject,
		gen.AdminCreateInviteRequestObject, gen.AdminCreateProviderRequestObject, gen.AdminPutProviderRequestObject:
		return true
	case gen.AdminSetUserStatusRequestObject:
		return request.Body.Status == gen.UserStatusWriteStatusActive
	case gen.AdminPutSettingRequestObject:
		return request.Key == settings.PasswordSignInKey
	case gen.AdminDeleteSettingRequestObject:
		return request.Key == settings.PasswordSignInKey
	case gen.AdminPutSettingsRequestObject:
		return slices.ContainsFunc(request.Body.Changes, func(change gen.SettingChange) bool {
			return change.Key == settings.PasswordSignInKey
		})
	default:
		return false
	}
}

// requireRecentSignIn returns the [gen.StrictMiddlewareFunc] that refuses the changes of [givesLastingAccess] with a
// 403 reconfirmation_required problem unless the administrator signed in within [auth.ReconfirmationWindow]. It has to
// run after the session middleware, which finds the administrator.
func requireRecentSignIn(now clock.Clock) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, _ string) gen.StrictHandlerFunc {
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			if !givesLastingAccess(request) {
				return next(ctx, w, r, request)
			}

			admin, err := administratorFrom(ctx)
			if err != nil {
				return nil, fmt.Errorf("asking for a recent sign-in: %w", err)
			}

			if auth.RequireRecentAuthentication(admin.Session, now.Now()) != nil {
				sendProblem(w, newProblem(ctx, http.StatusForbidden, codeReconfirmation,
					"Sign in again to change this; the last sign-in was too long ago."))

				return nil, nil //nolint:nilerr // The problem has been written; there is no response left to send.
			}

			return next(ctx, w, r, request)
		}
	}
}
