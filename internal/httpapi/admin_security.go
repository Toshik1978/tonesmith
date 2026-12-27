package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
)

// defaultSecurityEventsLimit is the page size when the request names none, as api/openapi.yaml declares.
const defaultSecurityEventsLimit = 50

// AdminListSecurityEvents lists the security events, newest first, a page at a time. The cursor of a
// response, opaque to clients, returns the page after it; a cursor the server did not issue gets a 400 problem. The
// actor and target are shown by email, and are null once the user is deleted. Events never hold tokens, passwords
// or setting values.
func (a *adminAPI) AdminListSecurityEvents(
	ctx context.Context,
	request gen.AdminListSecurityEventsRequestObject,
) (gen.AdminListSecurityEventsResponseObject, error) {
	if _, err := administratorFrom(ctx); err != nil {
		return nil, err
	}

	limit, cursor := defaultSecurityEventsLimit, ""
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}

	if request.Params.Cursor != nil {
		cursor = *request.Params.Cursor
	}

	page, err := a.events.List(ctx, cursor, limit)
	if errors.Is(err, securitylog.ErrInvalidCursor) {
		problem := invalidRequest(ctx, []fieldError{{Field: "cursor", Message: messageNotValid}})

		return gen.AdminListSecurityEventsdefaultApplicationProblemPlusJSONResponse{
			Body: problem, StatusCode: http.StatusBadRequest,
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("listing the security events: %w", err)
	}

	response := gen.AdminListSecurityEvents200JSONResponse{Events: make([]gen.SecurityEvent, len(page.Events))}

	for i, event := range page.Events {
		response.Events[i] = securityEventOf(event)
	}

	if page.NextCursor != "" {
		response.NextCursor = &page.NextCursor
	}

	return response, nil
}

// securityEventOf converts a stored event to its response form.
func securityEventOf(event securitylog.Entry) gen.SecurityEvent {
	var ip *string

	if event.IP != nil {
		text := event.IP.String()
		ip = &text
	}

	return gen.SecurityEvent{
		Id:            event.ID,
		OccurredAt:    event.OccurredAt,
		Kind:          string(event.Kind),
		Actor:         event.Actor,
		ActorId:       event.ActorID,
		Target:        event.Target,
		TargetId:      event.TargetID,
		Ip:            ip,
		CorrelationId: &event.CorrelationID,
		Detail:        &event.Detail,
	}
}
