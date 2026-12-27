package httpapi

import (
	"context"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// GetMe describes the signed-in user. Whether they are an administrator is the session middleware's evaluation for
// this request, never a stored flag.
func (*accountAPI) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	p, err := principalFrom(ctx)
	if err != nil {
		return nil, err
	}

	return gen.GetMe200JSONResponse{
		Id:          p.User.ID,
		Email:       p.User.Email,
		DisplayName: p.User.DisplayName,
		IsAdmin:     p.IsAdmin,
		CreatedAt:   p.User.CreatedAt,
	}, nil
}
