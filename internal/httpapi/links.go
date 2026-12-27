package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// inviteCookieLifetime is how long a browser keeps the token of an invite it opened, so that the next user of a shared
// one cannot join with it. The page inspects its link again right before it leaves for a provider.
const inviteCookieLifetime = 10 * time.Minute

// InspectLink describes the open one-time link whose token the web app read from the link's URL fragment. A token that
// names no open link gets a 410 link_gone problem, whatever the reason. The token is never logged.
//
// An open invite's token is also kept in the invite cookie for [inviteCookieLifetime], for joining through an identity
// provider: the browser leaves the page that holds the token, and the start of that sign-in reads it from there
// ([linkedSignInAPI.StartOidc]).
func (s *signInAPI) InspectLink(
	ctx context.Context,
	request gen.InspectLinkRequestObject,
) (gen.InspectLinkResponseObject, error) {
	link, err := s.links.InspectLink(ctx, request.Body.Token)
	if errors.Is(err, accounts.ErrLinkGone) {
		return gen.InspectLink410ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(linkGone(ctx)),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("inspecting a link: %w", err)
	}

	info := gen.InspectLink200JSONResponse{
		Id:        link.ID,
		Purpose:   gen.LinkInfoPurpose(link.Purpose),
		Email:     link.Email,
		ExpiresAt: link.ExpiresAt,
	}

	if link.Purpose == accounts.PurposeInvite {
		expiresAt := s.clock.Now().Add(inviteCookieLifetime)
		if link.ExpiresAt.Before(expiresAt) {
			expiresAt = link.ExpiresAt
		}

		return openInvite{info: info, cookie: s.inviteCookie, token: request.Body.Token, expiresAt: expiresAt}, nil
	}

	return info, nil
}

// openInvite is the response of inspecting an open invite: the description, with the token kept in the invite cookie.
type openInvite struct {
	info   gen.InspectLink200JSONResponse
	cookie auth.SessionCookie
	token  string
	// expiresAt is when the browser drops the cookie.
	expiresAt time.Time
}

func (o openInvite) VisitInspectLinkResponse(w http.ResponseWriter) error {
	o.cookie.Set(w, o.token, o.expiresAt)

	if err := o.info.VisitInspectLinkResponse(w); err != nil {
		return fmt.Errorf("writing the description of an invite: %w", err)
	}

	return nil
}

// CompleteLink completes an open link: it creates the account with the display name and password the holder chose and
// signs them in, setting the cookie of the session that the link service made in the same transaction. A reset link of
// an account with an authenticator app is answered like a password of one: a code is needed. A browser that
// is signed in gets a 409 signed_in problem, and the link stays open: completing it would replace the session of
// whoever is signed in there.
func (s *signInAPI) CompleteLink(
	ctx context.Context,
	request gen.CompleteLinkRequestObject,
) (gen.CompleteLinkResponseObject, error) {
	if _, err := principalFrom(ctx); err == nil {
		return completeLinkConflict(ctx, codeSignedIn, "You are signed in. Sign out first, then open the link again."),
			nil
	}

	input := accounts.CompleteLinkInput{
		Token: request.Body.Token, Password: request.Body.Password, Client: clientFrom(ctx),
	}
	if request.Body.DisplayName != nil {
		input.DisplayName = *request.Body.DisplayName
	}

	completion, err := s.links.CompleteLink(ctx, input)
	if err != nil {
		return completeLinkRefusal(ctx, err)
	}

	if completion.Started != nil {
		return codeNeeded{cookie: s.startedCookie, started: *completion.Started}, nil
	}

	return signedIn{cookie: s.cookie, token: completion.Token, expiresAt: completion.Session.AbsoluteExpiresAt}, nil
}

// completeLinkRefusal turns an error of [accounts.Links.CompleteLink] into the problem the contract names for it,
// and passes any other error on.
func completeLinkRefusal(ctx context.Context, err error) (gen.CompleteLinkResponseObject, error) {
	switch {
	case errors.Is(err, auth.ErrPasswordSignInOff):
		return gen.CompleteLink403ApplicationProblemPlusJSONResponse(passwordSignInOff(ctx)), nil
	case errors.Is(err, accounts.ErrLinkGone):
		return gen.CompleteLink410ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(linkGone(ctx)),
		}, nil
	case errors.Is(err, auth.ErrWeakPassword):
		return unacceptable(ctx, codeWeakPassword, weakPasswordDetail(err)), nil
	case errors.Is(err, accounts.ErrInvalidDisplayName):
		return unacceptable(ctx, codeInvalidDisplayName,
			"Enter a name of 1 to 80 characters without control characters."), nil
	case errors.Is(err, accounts.ErrAccountExists):
		return completeLinkConflict(ctx, codeEmailTaken, "An account with this email already exists."), nil
	default:
		return nil, fmt.Errorf("completing a link: %w", err)
	}
}

// completeLinkConflict is the 409 answer of completing a link.
func completeLinkConflict(ctx context.Context, code, detail string) gen.CompleteLinkResponseObject {
	return gen.CompleteLink409ApplicationProblemPlusJSONResponse{
		ConflictApplicationProblemPlusJSONResponse: conflict(ctx, code, detail),
	}
}

// unacceptable is the 422 answer of completing a link with a name or a password that the rules do not allow.
func unacceptable(ctx context.Context, code, detail string) gen.CompleteLinkResponseObject {
	return gen.CompleteLink422ApplicationProblemPlusJSONResponse(
		newProblem(ctx, http.StatusUnprocessableEntity, code, detail),
	)
}

// weakPasswordDetail tells the user which rule the password broke, err being a password policy violation.
func weakPasswordDetail(err error) string {
	switch {
	case errors.Is(err, auth.ErrPasswordTooShort):
		return fmt.Sprintf("The password must have at least %d characters.", auth.MinPasswordLength)
	case errors.Is(err, auth.ErrPasswordTooLong):
		return fmt.Sprintf("The password must have at most %d characters.", auth.MaxPasswordLength)
	default:
		return "The password is too common; choose another."
	}
}

// linkGone is the problem for a token that names no open link.
func linkGone(ctx context.Context) gen.Problem {
	return newProblem(ctx, http.StatusGone, codeLinkGone, "This link has expired or has already been used.")
}
