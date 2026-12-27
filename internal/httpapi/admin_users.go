package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// AdminListUsers lists every account, with the data of the account only, and the open invites. Whether a user is an
// administrator is evaluated now from the configured list.
func (a *adminAPI) AdminListUsers(
	ctx context.Context,
	_ gen.AdminListUsersRequestObject,
) (gen.AdminListUsersResponseObject, error) {
	if _, err := administratorFrom(ctx); err != nil {
		return nil, err
	}

	list, err := a.userAdmin.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the users: %w", err)
	}

	invites, err := a.adminLinks.ListInvites(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the invites: %w", err)
	}

	response := gen.AdminListUsers200JSONResponse{
		Users:   make([]gen.AdminUser, len(list)),
		Invites: make([]gen.Invite, len(invites)),
	}

	for i := range list {
		account := &list[i]
		response.Users[i] = gen.AdminUser{
			Id:                 account.ID,
			Email:              account.Email,
			DisplayName:        account.DisplayName,
			Status:             gen.AdminUserStatus(account.Status),
			IsAdmin:            a.admins.IsAdmin(account.Email),
			HasAuthenticator:   account.HasAuthenticator,
			CreatedAt:          account.CreatedAt,
			LastSignInAt:       account.LastSignInAt,
			ResetLinkExpiresAt: account.ResetLinkExpiresAt,
			SignInMethods:      signInMethodsOf(account.SignInMethods),
		}
	}

	for i, invite := range invites {
		response.Invites[i] = gen.Invite{
			Id: invite.ID, Email: invite.Email, CreatedAt: invite.CreatedAt, ExpiresAt: invite.ExpiresAt,
		}
	}

	return response, nil
}

// AdminSetUserStatus disables or enables an account. Disabling ends every session of the user and revokes their open
// reset link. The caller's own account gets a 409 own_account problem, the last active administrator a 409 last_admin
// one, and an unknown ID a 404.
func (a *adminAPI) AdminSetUserStatus(
	ctx context.Context,
	request gen.AdminSetUserStatusRequestObject,
) (gen.AdminSetUserStatusResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	change := a.userAdmin.Enable
	if request.Body.Status == gen.UserStatusWriteStatusDisabled {
		change = a.userAdmin.Disable
	}

	err = change(ctx, admin.User.ID, request.Id, clientFrom(ctx))

	switch {
	case errors.Is(err, accounts.ErrUserNotFound):
		return gen.AdminSetUserStatus404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: userNotFound(ctx),
		}, nil
	case errors.Is(err, accounts.ErrOwnAccount):
		return gen.AdminSetUserStatus409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: ownAccount(ctx),
		}, nil
	case errors.Is(err, accounts.ErrLastAdministrator):
		return gen.AdminSetUserStatus409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: lastAdministrator(ctx),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("setting a user's status: %w", err)
	}

	return gen.AdminSetUserStatus204Response{}, nil
}

// AdminDeleteUser deletes an account with everything that belongs to the person. It refuses as AdminSetUserStatus
// does.
func (a *adminAPI) AdminDeleteUser(
	ctx context.Context,
	request gen.AdminDeleteUserRequestObject,
) (gen.AdminDeleteUserResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = a.userAdmin.Delete(ctx, admin.User.ID, request.Id, clientFrom(ctx))

	switch {
	case errors.Is(err, accounts.ErrUserNotFound):
		return gen.AdminDeleteUser404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: userNotFound(ctx),
		}, nil
	case errors.Is(err, accounts.ErrOwnAccount):
		return gen.AdminDeleteUser409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: ownAccount(ctx),
		}, nil
	case errors.Is(err, accounts.ErrLastAdministrator):
		return gen.AdminDeleteUser409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: lastAdministrator(ctx),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("deleting a user: %w", err)
	}

	return gen.AdminDeleteUser204Response{}, nil
}

// AdminEndUserSessions ends every session of an account; the user may sign in again. An unknown ID gets a 404 problem.
//
//nolint:dupl // Alike in shape only: each operation has generated types of its own.
func (a *adminAPI) AdminEndUserSessions(
	ctx context.Context,
	request gen.AdminEndUserSessionsRequestObject,
) (gen.AdminEndUserSessionsResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = a.userAdmin.EndSessions(ctx, admin.User.ID, request.Id, clientFrom(ctx))
	if errors.Is(err, accounts.ErrUserNotFound) {
		return gen.AdminEndUserSessions404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: userNotFound(ctx),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("ending a user's sessions: %w", err)
	}

	return gen.AdminEndUserSessions204Response{}, nil
}

// AdminRemoveAuthenticator removes the authenticator app of an account, for a user who lost it, with its recovery
// codes and any sign-in that waits for a code, and ends the user's sessions when they had an app; without one the
// sessions stay, and a setup that waits for its first code is deleted. The caller's own account gets a 409 own_account
// problem, as they remove their app in their settings, and an unknown ID a 404.
func (a *adminAPI) AdminRemoveAuthenticator(
	ctx context.Context,
	request gen.AdminRemoveAuthenticatorRequestObject,
) (gen.AdminRemoveAuthenticatorResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	_, err = a.userAdmin.RemoveAuthenticator(ctx, admin.User.ID, request.Id, clientFrom(ctx))

	switch {
	case errors.Is(err, accounts.ErrUserNotFound):
		return gen.AdminRemoveAuthenticator404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: userNotFound(ctx),
		}, nil
	case errors.Is(err, accounts.ErrOwnAccount):
		return gen.AdminRemoveAuthenticator409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeOwnAccount,
				"Remove your own authenticator app in your settings."),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("removing an authenticator: %w", err)
	}

	return gen.AdminRemoveAuthenticator204Response{}, nil
}

// AdminIssueResetLink issues a reset link for an account, revoking its open one. This answer is the only place the
// link's URL ever appears: it is neither logged nor stored. The caller's own account gets a 409 own_account problem, as
// they change their password in their settings, and an unknown ID a 404.
func (a *adminAPI) AdminIssueResetLink(
	ctx context.Context,
	request gen.AdminIssueResetLinkRequestObject,
) (gen.AdminIssueResetLinkResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	link, url, err := a.adminLinks.IssueResetLink(ctx, issuerOf(admin), request.Id, clientFrom(ctx))

	switch {
	case errors.Is(err, accounts.ErrUserNotFound):
		return gen.AdminIssueResetLink404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: userNotFound(ctx),
		}, nil
	case errors.Is(err, accounts.ErrOwnAccount):
		return gen.AdminIssueResetLink409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeOwnAccount,
				"Change your own password in your settings."),
		}, nil
	case errors.Is(err, auth.ErrPasswordSignInOff):
		return gen.AdminIssueResetLink403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: gen.ForbiddenApplicationProblemPlusJSONResponse(
				passwordSignInOff(ctx),
			),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("issuing a reset link: %w", err)
	}

	return gen.AdminIssueResetLink201JSONResponse{Id: link.ID, Url: url, ExpiresAt: link.ExpiresAt}, nil
}

// AdminRevokeResetLink revokes the open reset link of an account; with none open it changes nothing. An unknown ID gets
// a 404 problem.
//
//nolint:dupl // Alike in shape only: each operation has generated types of its own.
func (a *adminAPI) AdminRevokeResetLink(
	ctx context.Context,
	request gen.AdminRevokeResetLinkRequestObject,
) (gen.AdminRevokeResetLinkResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = a.adminLinks.RevokeResetLink(ctx, admin.User.ID, request.Id, clientFrom(ctx))
	if errors.Is(err, accounts.ErrUserNotFound) {
		return gen.AdminRevokeResetLink404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: userNotFound(ctx),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("revoking a reset link: %w", err)
	}

	return gen.AdminRevokeResetLink204Response{}, nil
}

// AdminCreateInvite invites an address that has no account, revoking any open invite for it. The form of the address
// has been checked against the API document. This answer is the only place the link's URL ever appears: it is neither
// logged nor stored.
func (a *adminAPI) AdminCreateInvite(
	ctx context.Context,
	request gen.AdminCreateInviteRequestObject,
) (gen.AdminCreateInviteResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	link, url, err := a.adminLinks.IssueInvite(ctx, issuerOf(admin), string(request.Body.Email), clientFrom(ctx))
	if errors.Is(err, accounts.ErrAccountExists) {
		return gen.AdminCreateInvite409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeEmailTaken,
				"An account with this email already exists."),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("creating an invite: %w", err)
	}

	return gen.AdminCreateInvite201JSONResponse{Id: link.ID, Url: url, ExpiresAt: link.ExpiresAt}, nil
}

// issuerOf returns admin as the issuer of a link.
func issuerOf(admin principal) accounts.Issuer {
	return accounts.Issuer{UserID: admin.User.ID, SessionID: admin.Session.ID}
}

// AdminRevokeInvite revokes an open invite. An ID that names none (unknown, used, revoked or expired) gets a 404
// problem.
func (a *adminAPI) AdminRevokeInvite(
	ctx context.Context,
	request gen.AdminRevokeInviteRequestObject,
) (gen.AdminRevokeInviteResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = a.adminLinks.RevokeInvite(ctx, admin.User.ID, request.Id, clientFrom(ctx))
	if errors.Is(err, accounts.ErrInviteNotFound) {
		return gen.AdminRevokeInvite404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, "No pending invite has this ID."),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("revoking an invite: %w", err)
	}

	return gen.AdminRevokeInvite204Response{}, nil
}

// notFoundProblem is the problem for an ID that names nothing, which detail describes.
func notFoundProblem(ctx context.Context, detail string) gen.ProblemApplicationProblemPlusJSONResponse {
	return gen.ProblemApplicationProblemPlusJSONResponse(newProblem(ctx, http.StatusNotFound, codeNotFound, detail))
}

// userNotFound is the problem for an ID that names no account.
func userNotFound(ctx context.Context) gen.ProblemApplicationProblemPlusJSONResponse {
	return notFoundProblem(ctx, "No account has this ID.")
}

// ownAccount is the problem for an administrator who asks to disable, enable or delete their own account.
func ownAccount(ctx context.Context) gen.ConflictApplicationProblemPlusJSONResponse {
	return conflict(ctx, codeOwnAccount, "You cannot disable, enable or delete your own account here.")
}

// lastAdministrator is the problem for an action that would leave the instance without an active administrator.
func lastAdministrator(ctx context.Context) gen.ConflictApplicationProblemPlusJSONResponse {
	return conflict(ctx, codeLastAdmin,
		"This would leave the instance without an active administrator. Another administrator needs an active "+
			"account first.")
}

// signInMethodsOf returns the ways of signing in as the contract names them.
func signInMethodsOf(methods []accounts.SignInMethod) []gen.AdminUserSignInMethods {
	list := make([]gen.AdminUserSignInMethods, len(methods))
	for i, method := range methods {
		list[i] = gen.AdminUserSignInMethods(method)
	}

	return list
}
