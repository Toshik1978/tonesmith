package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"time"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// GetMe describes the signed-in user. Whether they are an administrator is the session middleware's evaluation for
// this request, never a stored flag.
func (a *accountAPI) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	me, err := a.describe(ctx, p, p.User)
	if err != nil {
		return nil, err
	}

	return gen.GetMe200JSONResponse(me), nil
}

// UpdateMe changes the signed-in user's display name and describes the user as now stored; without a display name it
// changes nothing. A name that is empty once trimmed or holds control characters gets a 422 invalid_display_name
// problem. Lengths outside the contract's bounds are refused by the request validation before it gets here.
func (a *accountAPI) UpdateMe(
	ctx context.Context,
	request gen.UpdateMeRequestObject,
) (gen.UpdateMeResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	user := p.User

	if name := request.Body.DisplayName; name != nil {
		user, err = a.users.SetDisplayName(ctx, p.User.ID, *name, clientFrom(ctx))
		if errors.Is(err, accounts.ErrInvalidDisplayName) {
			return gen.UpdateMedefaultApplicationProblemPlusJSONResponse{
				Body: newProblem(ctx, http.StatusUnprocessableEntity, codeInvalidDisplayName,
					"Enter a name of 1 to 80 characters without control characters."),
				StatusCode: http.StatusUnprocessableEntity,
			}, nil
		}

		if err != nil {
			return nil, fmt.Errorf("changing the display name: %w", gone(err))
		}
	}

	me, err := a.describe(ctx, p, user)
	if err != nil {
		return nil, err
	}

	return gen.UpdateMe200JSONResponse(me), nil
}

// ChangePassword sets the signed-in user's password and ends every other session of the user, keeping the one the
// request comes from. A user who has a password gives it as the current one: without it the request gets a 400
// invalid_request problem on current_password, and with a wrong one a 403 invalid_credentials problem, which counts
// and is throttled like a failed sign-in. A user who has none sets one only within five minutes of signing in, and
// later gets a 403 reconfirmation_required problem. A new password that breaks the password policy gets a 422
// weak_password problem. The passwords are never logged.
func (a *accountAPI) ChangePassword(
	ctx context.Context,
	request gen.ChangePasswordRequestObject,
) (gen.ChangePasswordResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	input := auth.ChangePasswordInput{
		UserID: p.User.ID, SessionID: p.Session.ID, NewPassword: request.Body.NewPassword, Client: clientFrom(ctx),
	}
	if request.Body.CurrentPassword != nil {
		input.CurrentPassword = *request.Body.CurrentPassword
	}

	if err = a.account.ChangePassword(ctx, input); err != nil {
		return a.changePasswordRefusal(ctx, err)
	}

	return gen.ChangePassword204Response{}, nil
}

// changePasswordRefusal turns an error of [auth.Account.ChangePassword] into the problem the contract names for it,
// and passes any other error on.
func (a *accountAPI) changePasswordRefusal(
	ctx context.Context,
	err error,
) (gen.ChangePasswordResponseObject, error) {
	if throttled, ok := errors.AsType[*auth.ThrottledError](err); ok {
		return newThrottledAnswer(ctx, a.now, throttled, wrongPasswordsDetail), nil
	}

	switch {
	case errors.Is(err, auth.ErrPasswordSignInOff):
		return gen.ChangePassword403ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				passwordSignInOff(ctx),
			),
		}, nil
	case errors.Is(err, auth.ErrWeakPassword):
		return gen.ChangePassword422ApplicationProblemPlusJSONResponse(
			newProblem(ctx, http.StatusUnprocessableEntity, codeWeakPassword, weakPasswordDetail(err)),
		), nil
	case errors.Is(err, auth.ErrCurrentPasswordRequired):
		return gen.ChangePassworddefaultApplicationProblemPlusJSONResponse{
			Body: invalidRequest(ctx, []fieldError{{
				Field: "current_password", Message: "Enter your current password.",
			}}),
			StatusCode: http.StatusBadRequest,
		}, nil
	case errors.Is(err, auth.ErrWrongCurrentPassword):
		return gen.ChangePassword403ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: wrongCurrentPassword(ctx),
		}, nil
	case errors.Is(err, auth.ErrReconfirmationRequired):
		return gen.ChangePassword403ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: signInAgain(ctx,
				"Sign in again to set a password; the last sign-in was too long ago."),
		}, nil
	default:
		return nil, fmt.Errorf("changing the password: %w", err)
	}
}

// ListMySessions lists the signed-in user's valid sessions, most recently used first, marking the one the request
// comes from. A session is described by its device, the last client address seen using it and when it was created and
// last used; never by its token.
func (a *accountAPI) ListMySessions(
	ctx context.Context,
	_ gen.ListMySessionsRequestObject,
) (gen.ListMySessionsResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	sessions, err := a.account.ListSessions(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the sessions: %w", err)
	}

	list := make(gen.ListMySessions200JSONResponse, len(sessions))

	for i := range sessions {
		session := &sessions[i]
		list[i] = gen.Session{
			Id:         session.ID,
			Current:    session.ID == p.Session.ID,
			CreatedAt:  session.CreatedAt,
			LastUsedAt: session.LastUsedAt,
			Device:     session.UserAgent,
		}

		if session.IP.IsValid() {
			ip := session.IP.String()
			list[i].Ip = &ip
		}
	}

	return list, nil
}

// EndAllMySessions signs the signed-in user out everywhere, here included, and removes the session cookie.
func (a *accountAPI) EndAllMySessions(
	ctx context.Context,
	_ gen.EndAllMySessionsRequestObject,
) (gen.EndAllMySessionsResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	if err = a.account.EndAllSessions(ctx, p.User.ID, clientFrom(ctx)); err != nil {
		return nil, fmt.Errorf("signing out everywhere: %w", err)
	}

	return signedOut{cookie: a.ownSession}, nil
}

// ExportMyData sends the signed-in user the archive of their data, in the format of docs/DATA-EXPORT.md, as a download
// that no cache may keep. The archive's content is never logged.
func (a *accountAPI) ExportMyData(
	ctx context.Context,
	_ gen.ExportMyDataRequestObject,
) (gen.ExportMyDataResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	archive, err := a.export.Build(ctx, export.Request{
		UserID: p.User.ID, SessionID: p.Session.ID, Client: clientFrom(ctx),
	})
	if err != nil {
		return nil, fmt.Errorf("exporting the user's data: %w", gone(err))
	}

	return exportDownload(archive), nil
}

// exportDownload is the response of a data export: the archive as an attachment, in a response no cache may keep.
type exportDownload export.Archive

func (d exportDownload) VisitExportMyDataResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.FileName}))

	err := gen.ExportMyData200ApplicationzipResponse{
		Body: bytes.NewReader(d.Content), ContentLength: int64(len(d.Content)),
	}.VisitExportMyDataResponse(w)
	if err != nil {
		return fmt.Errorf("sending the data export: %w", err)
	}

	return nil
}

// DeleteMyAccount deletes the signed-in user's account with everything that belongs to them, which signs them out
// everywhere, and removes the session cookie. The request confirms with the text DELETE, which the request validation
// enforces, and the user says again who they are: with their password, checked as [accountAPI.ChangePassword] checks
// the current one, or, without one, by a sign-in within the last five minutes. The last administrator with an active
// account gets a 409 last_admin problem. A refused deletion changes nothing. The password is never logged.
func (a *accountAPI) DeleteMyAccount(
	ctx context.Context,
	request gen.DeleteMyAccountRequestObject,
) (gen.DeleteMyAccountResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	input := accounts.DeleteAccountInput{
		UserID: p.User.ID, SessionID: p.Session.ID, Confirmation: string(request.Body.Confirm), Client: clientFrom(ctx),
	}
	if request.Body.Password != nil {
		input.Password = *request.Body.Password
	}

	if err = a.deletion.Delete(ctx, input); err != nil {
		return a.deleteAccountRefusal(ctx, err)
	}

	return signedOut{cookie: a.ownSession}, nil
}

// deleteAccountRefusal turns an error of [accounts.AccountDeletion.Delete] into the problem the contract names for
// it, and passes any other error on.
func (a *accountAPI) deleteAccountRefusal(
	ctx context.Context,
	err error,
) (gen.DeleteMyAccountResponseObject, error) {
	if throttled, ok := errors.AsType[*auth.ThrottledError](err); ok {
		return newThrottledAnswer(ctx, a.now, throttled, wrongPasswordsDetail), nil
	}

	switch {
	case errors.Is(err, auth.ErrCurrentPasswordRequired):
		return gen.DeleteMyAccountdefaultApplicationProblemPlusJSONResponse{
			Body:       invalidRequest(ctx, []fieldError{{Field: "password", Message: "Enter your password."}}),
			StatusCode: http.StatusBadRequest,
		}, nil
	case errors.Is(err, auth.ErrWrongCurrentPassword):
		return gen.DeleteMyAccount403ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: wrongCurrentPassword(ctx),
		}, nil
	case errors.Is(err, auth.ErrReconfirmationRequired):
		return gen.DeleteMyAccount403ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: signInAgain(ctx,
				"Sign in again to delete your account; the last sign-in was too long ago."),
		}, nil
	case errors.Is(err, accounts.ErrLastAdministrator):
		return gen.DeleteMyAccount409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: lastAdministrator(ctx),
		}, nil
	default:
		return nil, fmt.Errorf("deleting the account: %w", err)
	}
}

// RemovePassword removes the password of the signed-in user, with their authenticator app and its recovery codes, and
// ends their other sessions; it does nothing for a user without a password. It needs a sign-in within the last five
// minutes (403 reconfirmation_required), and a user with no other way to sign in gets a 409 last_sign_in_method
// problem.
func (a *accountAPI) RemovePassword(
	ctx context.Context,
	_ gen.RemovePasswordRequestObject,
) (gen.RemovePasswordResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	if err = a.authenticators.RemovePassword(ctx, p.User.ID, p.Session.ID, clientFrom(ctx)); err != nil {
		problem, ok := passkeyProblem(ctx, err)
		if !ok {
			return nil, fmt.Errorf("removing the password: %w", err)
		}

		return gen.RemovePassworddefaultApplicationProblemPlusJSONResponse{
			Body: problem, StatusCode: problem.Status,
		}, nil
	}

	return gen.RemovePassword204Response{}, nil
}

// GetMySecurity tells how the signed-in user's account is protected: whether it has an authenticator app, and when it
// has, since when and how many recovery codes are left; its passkeys, and whether more can be added; and whether the
// password can be removed because another way to sign in remains.
func (a *accountAPI) GetMySecurity(
	ctx context.Context,
	_ gen.GetMySecurityRequestObject,
) (gen.GetMySecurityResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	addedAt, err := a.authenticators.AddedAt(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("describing the security of the account: %w", err)
	}

	passkeys, err := a.passkeys.List(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("describing the security of the account: %w", err)
	}

	removable, err := a.authenticators.PasswordRemovable(ctx, p.User.ID)
	if err != nil {
		return nil, fmt.Errorf("describing the security of the account: %w", err)
	}

	security := gen.AccountSecurity{
		Passkeys:          make([]gen.Passkey, len(passkeys)),
		PasskeysAvailable: a.passkeys.Available(),
		PasswordRemovable: removable,
	}
	for i := range passkeys {
		security.Passkeys[i] = passkeyOf(passkeys[i])
	}

	if addedAt != nil {
		left, err := a.authenticators.RecoveryCodesLeft(ctx, p.User.ID)
		if err != nil {
			return nil, fmt.Errorf("describing the security of the account: %w", err)
		}

		security.Authenticator = &struct {
			AddedAt           time.Time `json:"added_at"`
			RecoveryCodesLeft int       `json:"recovery_codes_left"`
		}{AddedAt: *addedAt, RecoveryCodesLeft: left}
	}

	return gen.GetMySecurity200JSONResponse(security), nil
}

// StartAuthenticator starts the setup of an authenticator app and shows its key, this once, as text and as a QR code.
// It needs a sign-in within the last five minutes (403 reconfirmation_required). A user who has an app gets a 409
// authenticator_exists problem, and one without a password a 409 password_required one. The key is never logged.
func (a *accountAPI) StartAuthenticator(
	ctx context.Context,
	_ gen.StartAuthenticatorRequestObject,
) (gen.StartAuthenticatorResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	setup, err := a.authenticators.Start(ctx, p.User.ID, p.Session.ID)

	switch {
	case errors.Is(err, auth.ErrReconfirmationRequired):
		return gen.StartAuthenticator403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: changeAuthenticatorAgain(ctx),
		}, nil
	case errors.Is(err, auth.ErrAuthenticatorExists):
		return gen.StartAuthenticator409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeAuthenticatorExists,
				"An authenticator app is set up already."),
		}, nil
	case errors.Is(err, auth.ErrPasswordRequired):
		return gen.StartAuthenticator409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codePasswordRequired,
				"Set a password first; the authenticator app protects it."),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("setting up an authenticator: %w", err)
	}

	return gen.StartAuthenticator201JSONResponse{
		Key: setup.Key, QrCode: "data:image/png;base64," + base64.StdEncoding.EncodeToString(setup.QRCode),
	}, nil
}

// ConfirmAuthenticator confirms the setup with a code of the app, ends the user's other sessions and shows the recovery
// codes, this once. It needs a sign-in within the last five minutes (403 reconfirmation_required). A wrong code gets a
// 422 invalid_code problem, and a user who started no setup a 409 no_setup one. The codes are never logged.
func (a *accountAPI) ConfirmAuthenticator(
	ctx context.Context,
	request gen.ConfirmAuthenticatorRequestObject,
) (gen.ConfirmAuthenticatorResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	codes, err := a.authenticators.Confirm(ctx, p.User.ID, p.Session.ID, request.Body.Code, clientFrom(ctx))

	switch {
	case errors.Is(err, auth.ErrReconfirmationRequired):
		return gen.ConfirmAuthenticator403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: changeAuthenticatorAgain(ctx),
		}, nil
	case errors.Is(err, auth.ErrNoAuthenticatorSetup):
		return gen.ConfirmAuthenticator409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeNoSetup,
				"No setup of an authenticator app is waiting."),
		}, nil
	case errors.Is(err, auth.ErrWrongCode):
		return gen.ConfirmAuthenticator422ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(
				newProblem(ctx, http.StatusUnprocessableEntity, codeInvalidCode, wrongCodeDetail),
			),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("confirming an authenticator: %w", err)
	}

	return gen.ConfirmAuthenticator200JSONResponse{Codes: codes}, nil
}

// RemoveAuthenticator removes the user's authenticator app with its recovery codes, or does nothing without one. It
// needs a sign-in within the last five minutes (403 reconfirmation_required).
func (a *accountAPI) RemoveAuthenticator(
	ctx context.Context,
	_ gen.RemoveAuthenticatorRequestObject,
) (gen.RemoveAuthenticatorResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = a.authenticators.Remove(ctx, p.User.ID, p.Session.ID, clientFrom(ctx))
	if errors.Is(err, auth.ErrReconfirmationRequired) {
		return gen.RemoveAuthenticator403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: changeAuthenticatorAgain(ctx),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("removing the authenticator: %w", err)
	}

	return gen.RemoveAuthenticator204Response{}, nil
}

// RenewRecoveryCodes makes new recovery codes in place of all earlier ones and shows them, this once. It needs a
// sign-in within the last five minutes (403 reconfirmation_required). A user without an authenticator app gets a 404
// not_found problem. The codes are never logged.
func (a *accountAPI) RenewRecoveryCodes(
	ctx context.Context,
	_ gen.RenewRecoveryCodesRequestObject,
) (gen.RenewRecoveryCodesResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	codes, err := a.authenticators.RenewRecoveryCodes(ctx, p.User.ID, p.Session.ID, clientFrom(ctx))

	switch {
	case errors.Is(err, auth.ErrReconfirmationRequired):
		return gen.RenewRecoveryCodes403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: changeAuthenticatorAgain(ctx),
		}, nil
	case errors.Is(err, auth.ErrNoAuthenticator):
		return gen.RenewRecoveryCodes404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, "No authenticator app is set up."),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("making new recovery codes: %w", err)
	}

	return gen.RenewRecoveryCodes200JSONResponse{Codes: codes}, nil
}

// changeAuthenticatorAgain is the problem for a change of the authenticator app that needs a recent sign-in.
func changeAuthenticatorAgain(ctx context.Context) gen.ForbiddenApplicationProblemPlusJSONResponse {
	return gen.ForbiddenApplicationProblemPlusJSONResponse(newProblem(ctx, http.StatusForbidden, codeReconfirmation,
		"Sign in again to change this; the last sign-in was too long ago."))
}

// describe returns user, the signed-in user of p, as the Me of the contract. How they sign in, and whether they could
// again, is read for each answer, as it can change at any time.
func (a *accountAPI) describe(ctx context.Context, p principal, user accounts.User) (gen.Me, error) {
	hasPassword, err := a.users.HasPassword(ctx, user.ID)
	if err != nil {
		return gen.Me{}, fmt.Errorf("describing the signed-in user: %w", gone(err))
	}

	addedAt, err := a.authenticators.AddedAt(ctx, user.ID)
	if err != nil {
		return gen.Me{}, fmt.Errorf("describing the signed-in user: %w", err)
	}

	passkeys, err := a.passkeys.List(ctx, user.ID)
	if err != nil {
		return gen.Me{}, fmt.Errorf("describing the signed-in user: %w", err)
	}

	canSignInAgain, err := a.authenticators.CanSignInAgain(ctx, user.ID)
	if err != nil {
		return gen.Me{}, fmt.Errorf("describing the signed-in user: %w", err)
	}

	return gen.Me{
		Id:          user.ID,
		Email:       user.Email,
		DisplayName: user.DisplayName,
		IsAdmin:     p.IsAdmin,
		HasPassword: hasPassword,

		HasAuthenticator: addedAt != nil,
		HasPasskey:       len(passkeys) > 0,
		CanSignInAgain:   canSignInAgain,
		ExternalAuth:     a.external,
		CreatedAt:        user.CreatedAt,
	}, nil
}

// gone returns err, or, when it says that the signed-in user's account no longer exists, an error that is answered as a
// request without a session is: the account was deleted while the request ran.
func gone(err error) error {
	if errors.Is(err, accounts.ErrUserNotFound) {
		return fmt.Errorf("%w: %w", auth.ErrNoSession, err)
	}

	return err
}

// wrongCodeDetail refuses a code of an authenticator app, or a recovery code, that is not accepted.
const wrongCodeDetail = "The code is not correct."

// wrongPasswordsDetail tells why a signed-in user's password is not checked for a while.
const wrongPasswordsDetail = "Too many wrong passwords. Try again later." //nolint:gosec // A message, not a credential.

// wrongCurrentPassword is the problem for a signed-in user who gave a password that is not theirs. It is a 403, as the
// session is valid.
func wrongCurrentPassword(ctx context.Context) gen.ProblemApplicationProblemPlusJSONResponse {
	return gen.ProblemApplicationProblemPlusJSONResponse(
		newProblem(ctx, http.StatusForbidden, codeInvalidCredentials, "The password is not correct."),
	)
}

// signInAgain is the problem for a change that only a recent sign-in allows, with the given detail.
func signInAgain(ctx context.Context, detail string) gen.ProblemApplicationProblemPlusJSONResponse {
	return gen.ProblemApplicationProblemPlusJSONResponse(
		newProblem(ctx, http.StatusForbidden, codeReconfirmation, detail),
	)
}
