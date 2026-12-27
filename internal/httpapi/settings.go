package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/settings"
)

// maxExactInteger is the first integer that a JSON number decoded as a float64 can no longer tell from its neighbour:
// 2^53 and 2^53+1 both decode to 2^53.
const maxExactInteger = 1 << 53

// ListMySettings lists the signed-in user's settings: every declared user setting that is not the service's own, with
// the value in effect, and secrets as set or not set.
func (a *accountAPI) ListMySettings(
	ctx context.Context,
	_ gen.ListMySettingsRequestObject,
) (gen.ListMySettingsResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	list, err := listSettings(ctx, a.settings, p, settings.ScopeUser)
	if err != nil {
		return nil, err
	}

	return gen.ListMySettings200JSONResponse(list), nil
}

// PutMySetting stores the signed-in user's setting and returns it as it is listed: a secret without its value. A key
// that is no setting of a user gets a 404 problem, and a value that does not fit the declaration a 422
// invalid_setting problem that names the value field and never repeats the value.
//
//nolint:dupl // Alike, but each answers with the types of its own operation.
func (a *accountAPI) PutMySetting(
	ctx context.Context,
	request gen.PutMySettingRequestObject,
) (gen.PutMySettingResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	view, err := putSetting(ctx, a.settings, p, settings.ScopeUser, request.Key, request.Body.Value)
	if problem := settingProblem(ctx, err); problem != nil {
		return gen.PutMySettingdefaultApplicationProblemPlusJSONResponse{
			Body: *problem, StatusCode: problem.Status,
		}, nil
	}

	if err != nil {
		return nil, err
	}

	return gen.PutMySetting200JSONResponse(view), nil
}

// DeleteMySetting removes the signed-in user's stored value of a setting, so that its default applies again; a removed
// secret is gone. Removing a setting that holds no value succeeds. A key that is no setting of a user gets a 404
// problem.
func (a *accountAPI) DeleteMySetting(
	ctx context.Context,
	request gen.DeleteMySettingRequestObject,
) (gen.DeleteMySettingResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = deleteSetting(ctx, a.settings, p, settings.ScopeUser, request.Key)
	if problem := settingProblem(ctx, err); problem != nil {
		return gen.DeleteMySettingdefaultApplicationProblemPlusJSONResponse{
			Body: *problem, StatusCode: problem.Status,
		}, nil
	}

	if err != nil {
		return nil, err
	}

	return gen.DeleteMySetting204Response{}, nil
}

// AdminListSettings lists the instance settings, with the value in effect, and secrets as set or not set. The keys of
// pattern declarations are left out: each is shown with the object its slug names, such as the client secret of an
// identity provider.
func (a *adminAPI) AdminListSettings(
	ctx context.Context,
	_ gen.AdminListSettingsRequestObject,
) (gen.AdminListSettingsResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	list, err := listSettings(ctx, a.adminSettings, admin, settings.ScopeInstance)
	if err != nil {
		return nil, err
	}

	return gen.AdminListSettings200JSONResponse(list), nil
}

// AdminPutSetting stores an instance setting, records instance_setting_changed with its key and never the value, and
// returns it as it is listed. Besides the problems of PutMySetting, turning password sign-in off gets a 409
// no_enabled_provider problem while no identity provider is enabled, and a 409 admin_identity_required problem unless
// the administrator can sign in without a password. Sessions that exist stay.
//
//nolint:dupl // Alike, but each answers with the types of its own operation.
func (a *adminAPI) AdminPutSetting(
	ctx context.Context,
	request gen.AdminPutSettingRequestObject,
) (gen.AdminPutSettingResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	view, err := putSetting(ctx, a.adminSettings, admin, settings.ScopeInstance, request.Key, request.Body.Value)
	if problem := settingProblem(ctx, err); problem != nil {
		return gen.AdminPutSettingdefaultApplicationProblemPlusJSONResponse{
			Body: *problem, StatusCode: problem.Status,
		}, nil
	}

	if err != nil {
		return nil, err
	}

	return gen.AdminPutSetting200JSONResponse(view), nil
}

// AdminPutSettings makes several changes of instance settings, all of them or none, and returns the changed settings
// in the order of the changes. A null value brings the default back. A 422 invalid_setting problem names every refused
// change by its key, a secret and a key named twice included; the other problems are those of AdminPutSetting.
func (a *adminAPI) AdminPutSettings(
	ctx context.Context,
	request gen.AdminPutSettingsRequestObject,
) (gen.AdminPutSettingsResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	var views []settings.View

	writes, err := writesOf(request.Body.Changes)
	if err == nil {
		views, err = a.adminSettings.PutAll(ctx, actorOf(ctx, admin), writes)
	}

	if problem := settingProblem(ctx, err); problem != nil {
		return gen.AdminPutSettingsdefaultApplicationProblemPlusJSONResponse{
			Body: *problem, StatusCode: problem.Status,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("storing several instance settings: %w", err)
	}

	return gen.AdminPutSettings200JSONResponse(settingsOf(views)), nil
}

// AdminDeleteSetting removes the stored value of an instance setting, so that its default applies again, and records
// instance_setting_changed when there was one. A key that is no setting of the instance gets a 404 problem, and a
// default that the setting's guard refuses the problems of AdminPutSetting.
func (a *adminAPI) AdminDeleteSetting(
	ctx context.Context,
	request gen.AdminDeleteSettingRequestObject,
) (gen.AdminDeleteSettingResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = deleteSetting(ctx, a.adminSettings, admin, settings.ScopeInstance, request.Key)
	if problem := settingProblem(ctx, err); problem != nil {
		return gen.AdminDeleteSettingdefaultApplicationProblemPlusJSONResponse{
			Body: *problem, StatusCode: problem.Status,
		}, nil
	}

	if err != nil {
		return nil, err
	}

	return gen.AdminDeleteSetting204Response{}, nil
}

// AdminGetPasswordSignIn tells the administrator whether password sign-in is on, why turning it off would be refused
// for them now, if it would, and how many active users could not sign in while it is off.
func (a *adminAPI) AdminGetPasswordSignIn(
	ctx context.Context,
	_ gen.AdminGetPasswordSignInRequestObject,
) (gen.AdminGetPasswordSignInResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	status, err := a.adminProviders.PasswordSignInStatus(ctx, admin.User.ID)
	if err != nil {
		return nil, fmt.Errorf("reading the state of password sign-in: %w", err)
	}

	response := gen.AdminGetPasswordSignIn200JSONResponse{
		Enabled: status.On, UsersWithoutIdentity: status.UsersWithoutIdentity,
	}

	switch {
	case errors.Is(status.Refusal, oidc.ErrNoEnabledProvider):
		response.Refusal = new(gen.PasswordSignInStatusRefusalNoEnabledProvider)
	case errors.Is(status.Refusal, oidc.ErrAdminIdentityRequired):
		response.Refusal = new(gen.PasswordSignInStatusRefusalAdminIdentityRequired)
	}

	return response, nil
}

// listSettings returns the settings of scope for p, read through service.
func listSettings(
	ctx context.Context,
	service *settings.Service,
	p principal,
	scope settings.Scope,
) ([]gen.Setting, error) {
	views, err := service.List(ctx, actorOf(ctx, p), scope)
	if err != nil {
		return nil, fmt.Errorf("listing the %s settings: %w", scope, err)
	}

	return settingsOf(views), nil
}

// putSetting stores value, as the request body decoded it, as the setting key of scope for p, through service.
func putSetting(
	ctx context.Context,
	service *settings.Service,
	p principal,
	scope settings.Scope,
	key string,
	value any,
) (gen.Setting, error) {
	raw, err := encodeValue(value)
	if err != nil {
		return gen.Setting{}, err
	}

	view, err := service.Put(ctx, actorOf(ctx, p), scope, key, raw)
	if err != nil {
		return gen.Setting{}, fmt.Errorf("storing a %s setting: %w", scope, err)
	}

	return settingOf(&view), nil
}

// deleteSetting removes the stored value of the setting key of scope for p, through service.
func deleteSetting(
	ctx context.Context,
	service *settings.Service,
	p principal,
	scope settings.Scope,
	key string,
) error {
	if err := service.Delete(ctx, actorOf(ctx, p), scope, key); err != nil {
		return fmt.Errorf("removing a %s setting: %w", scope, err)
	}

	return nil
}

// writesOf returns changes as the settings service takes them, a null value as the removal of the stored one, or a
// [settings.InvalidValuesError] that names those whose value cannot be taken as it is.
func writesOf(changes []gen.SettingChange) ([]settings.Write, error) {
	writes := make([]settings.Write, len(changes))

	var refused []settings.RefusedValue

	for i, change := range changes {
		writes[i].Key = change.Key
		if change.Value == nil {
			continue
		}

		raw, err := encodeValue(change.Value)
		if invalid, ok := errors.AsType[*settings.InvalidValueError](err); ok {
			refused = append(refused, settings.RefusedValue{Key: change.Key, Reason: invalid.Reason})
		} else if err != nil {
			return nil, err
		}

		writes[i].Value = raw
	}

	if len(refused) > 0 {
		return nil, &settings.InvalidValuesError{Refused: refused}
	}

	return writes, nil
}

// actorOf returns p as the actor of the settings service, acting from the client address of the request of ctx.
func actorOf(ctx context.Context, p principal) settings.Actor {
	return settings.Actor{UserID: p.User.ID, Admin: p.IsAdmin, IP: clientFrom(ctx).IP}
}

// encodeValue returns value, as the request body decoded it, in the JSON form the settings service validates. A number
// beyond 2^53 cannot be told from its neighbours once decoded, so it is refused rather than stored as a different
// number than the one sent.
func encodeValue(value any) (json.RawMessage, error) {
	if number, ok := value.(float64); ok && math.Abs(number) >= maxExactInteger {
		return nil, &settings.InvalidValueError{Reason: "number too large to be exact"}
	}

	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encoding the value: %w", err)
	}

	return raw, nil
}

// settingsOf returns views as Settings of the contract.
func settingsOf(views []settings.View) []gen.Setting {
	list := make([]gen.Setting, len(views))
	for i := range views {
		list[i] = settingOf(&views[i])
	}

	return list
}

// settingOf returns view as the Setting of the contract. A secret's view holds no value, so neither does its Setting.
func settingOf(view *settings.View) gen.Setting {
	setting := gen.Setting{
		Key:       view.Key,
		Type:      gen.SettingType(view.Type),
		Secret:    view.Secret,
		Value:     view.Value,
		Default:   view.Default,
		Minimum:   view.Minimum,
		Maximum:   view.Maximum,
		Set:       &view.Set,
		UpdatedAt: view.UpdatedAt,
	}

	if len(view.Choices) > 0 {
		setting.Choices = &view.Choices
	}

	if view.Retired != "" {
		setting.Retired = &view.Retired
	}

	return setting
}

// settingProblem returns the problem for an error of the settings service that the client caused, or nil for nil and
// for any other error. The messages never repeat the value, which may be a secret.
func settingProblem(ctx context.Context, err error) *gen.Problem {
	switch {
	case errors.Is(err, settings.ErrUnknownSetting):
		return new(newProblem(ctx, http.StatusNotFound, codeNotFound, "No such setting."))
	case errors.Is(err, oidc.ErrNoEnabledProvider):
		return new(newProblem(ctx, http.StatusConflict, codeNoEnabledProvider,
			"Enable an identity provider first: nobody could sign in with password sign-in turned off."))
	case errors.Is(err, oidc.ErrAdminIdentityRequired):
		return new(newProblem(ctx, http.StatusConflict, codeAdminIdentity,
			"Link an identity at an enabled provider to your account, or add a passkey, so that you can sign in "+
				"with password sign-in turned off."))
	}

	// A group of changes names each refused one by its key, a single change its value field.
	if group, ok := errors.AsType[*settings.InvalidValuesError](err); ok {
		fields := make([]fieldError, len(group.Refused))
		for i, refused := range group.Refused {
			fields[i] = fieldError{Field: refused.Key, Message: sentence(refused.Reason)}
		}

		return new(fieldProblem(ctx, http.StatusUnprocessableEntity, codeInvalidSetting,
			"Some values do not fit their settings.", fields))
	}

	refused, ok := errors.AsType[*settings.InvalidValueError](err)
	if !ok {
		return nil
	}

	return new(fieldProblem(ctx, http.StatusUnprocessableEntity, codeInvalidSetting,
		"The value does not fit the setting.", []fieldError{{Field: "value", Message: sentence(refused.Reason)}}))
}

// sentence returns a reason, in lower case and without a full stop, as a sentence.
func sentence(reason string) string {
	first, size := utf8.DecodeRuneInString(reason)

	return string(unicode.ToUpper(first)) + strings.TrimSuffix(reason[size:], ".") + "."
}
