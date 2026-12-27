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

	views, err := a.settings.List(ctx, actorOf(ctx, p), settings.ScopeUser)
	if err != nil {
		return nil, fmt.Errorf("listing the settings: %w", err)
	}

	list := make(gen.ListMySettings200JSONResponse, len(views))
	for i := range views {
		list[i] = settingOf(&views[i])
	}

	return list, nil
}

// PutMySetting stores the signed-in user's setting and returns it as it is listed: a secret without its value. A key
// that is no setting of a user gets a 404 problem, and a value that does not fit the declaration a 422
// invalid_setting problem that names the value field and never repeats the value.
func (a *accountAPI) PutMySetting(
	ctx context.Context,
	request gen.PutMySettingRequestObject,
) (gen.PutMySettingResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	var view settings.View

	raw, err := encodeValue(request.Body.Value)
	if err == nil {
		view, err = a.settings.Put(ctx, actorOf(ctx, p), settings.ScopeUser, request.Key, raw)
	}

	if problem := settingProblem(ctx, err); problem != nil {
		return gen.PutMySettingdefaultApplicationProblemPlusJSONResponse{
			Body: *problem, StatusCode: problem.Status,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("storing a setting: %w", err)
	}

	return gen.PutMySetting200JSONResponse(settingOf(&view)), nil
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

	err = a.settings.Delete(ctx, actorOf(ctx, p), settings.ScopeUser, request.Key)
	if problem := settingProblem(ctx, err); problem != nil {
		return gen.DeleteMySettingdefaultApplicationProblemPlusJSONResponse{
			Body: *problem, StatusCode: problem.Status,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("removing a setting: %w", err)
	}

	return gen.DeleteMySetting204Response{}, nil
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
	if errors.Is(err, settings.ErrUnknownSetting) {
		return new(newProblem(ctx, http.StatusNotFound, codeNotFound, "No such setting."))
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
