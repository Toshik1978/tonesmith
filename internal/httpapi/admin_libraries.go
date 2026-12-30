package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
	"github.com/Toshik1978/tonesmith/internal/library"
)

// folderNotFound explains [library.ErrFolderNotFound]. It does not tell which of the two it is.
const folderNotFound = "This folder is not there, or it is not in a folder that is open to ToneSmith."

// AdminListLibraryFolders lists the folders below one, or without a parent the roots, that can be connected or looked
// into. It names no files.
func (a *adminAPI) AdminListLibraryFolders(
	ctx context.Context,
	request gen.AdminListLibraryFoldersRequestObject,
) (gen.AdminListLibraryFoldersResponseObject, error) {
	if _, err := administratorFrom(ctx); err != nil {
		return nil, err
	}

	var parent string
	if request.Params.Parent != nil {
		parent = *request.Params.Parent
	}

	folders, err := a.libraries.Folders(ctx, parent)

	switch {
	case errors.Is(err, library.ErrFolderNotFound):
		return gen.AdminListLibraryFolders404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, folderNotFound),
		}, nil
	case errors.Is(err, library.ErrFolderUnreadable):
		return gen.AdminListLibraryFolders422ApplicationProblemPlusJSONResponse(folderUnreadable(ctx)), nil
	case err != nil:
		return nil, fmt.Errorf("listing the folders: %w", err)
	}

	response := make(gen.AdminListLibraryFolders200JSONResponse, len(folders))
	for i, folder := range folders {
		response[i] = gen.LibraryFolder{Name: folder.Name, Path: folder.Path}
	}

	return response, nil
}

// AdminListLibraries lists every library, whoever it belongs to, with its state and counts.
func (a *adminAPI) AdminListLibraries(
	ctx context.Context,
	_ gen.AdminListLibrariesRequestObject,
) (gen.AdminListLibrariesResponseObject, error) {
	if _, err := administratorFrom(ctx); err != nil {
		return nil, err
	}

	list, err := a.libraries.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the libraries: %w", err)
	}

	response := make(gen.AdminListLibraries200JSONResponse, len(list))
	for i := range list {
		response[i] = adminLibraryOf(list[i])
	}

	return response, nil
}

// AdminCreateLibrary connects a folder as the library of a user. A field that is refused gets a 422 invalid_library
// problem, a folder that the service cannot list a 422 folder_unreadable one, and one that is, or is inside or around,
// a connected one a 409 folder_taken one.
func (a *adminAPI) AdminCreateLibrary(
	ctx context.Context,
	request gen.AdminCreateLibraryRequestObject,
) (gen.AdminCreateLibraryResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	connected, err := a.libraries.Connect(ctx, admin.User.ID, library.ConnectInput{
		OwnerID: request.Body.OwnerId, Name: request.Body.Name, Kind: library.KindFolder, Path: request.Body.Path,
	}, clientFrom(ctx))

	refused := func(problem gen.Problem) gen.AdminCreateLibraryResponseObject {
		return gen.AdminCreateLibrary422ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse(problem),
		}
	}

	switch {
	case errors.Is(err, library.ErrInvalidName):
		return refused(invalidLibraryName(ctx)), nil
	// The ID of no user is the domain's word for everyone.
	case errors.Is(err, library.ErrOwnerNotFound), errors.Is(err, library.ErrSharingUnavailable):
		return refused(invalidLibrary(ctx, "owner_id", "This user has no account.")), nil
	case errors.Is(err, library.ErrFolderNotFound):
		return refused(invalidLibrary(ctx, "path", folderNotFound)), nil
	case errors.Is(err, library.ErrFolderUnreadable):
		return refused(folderUnreadable(ctx)), nil
	case errors.Is(err, library.ErrFolderTaken):
		return gen.AdminCreateLibrary409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, codeFolderTaken,
				"This folder is connected already, or it is inside or around a connected one."),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("connecting a folder: %w", err)
	}

	return gen.AdminCreateLibrary201JSONResponse(adminLibraryOf(connected)), nil
}

// AdminUpdateLibrary gives a library another name. An unknown ID gets a 404 problem.
func (a *adminAPI) AdminUpdateLibrary(
	ctx context.Context,
	request gen.AdminUpdateLibraryRequestObject,
) (gen.AdminUpdateLibraryResponseObject, error) {
	if _, err := administratorFrom(ctx); err != nil {
		return nil, err
	}

	err := a.libraries.Change(ctx, request.Id, request.Body.Name)

	switch {
	case errors.Is(err, library.ErrInvalidName):
		return gen.AdminUpdateLibrary422ApplicationProblemPlusJSONResponse(invalidLibraryName(ctx)), nil
	case errors.Is(err, library.ErrLibraryNotFound):
		return gen.AdminUpdateLibrary404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: libraryNotFound(ctx),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("renaming a library: %w", err)
	}

	return gen.AdminUpdateLibrary204Response{}, nil
}

// AdminDeleteLibrary disconnects a library; the files of its folder stay. An unknown ID gets a 404 problem.
//
//nolint:dupl // Alike in shape only: each operation has generated types of its own.
func (a *adminAPI) AdminDeleteLibrary(
	ctx context.Context,
	request gen.AdminDeleteLibraryRequestObject,
) (gen.AdminDeleteLibraryResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	err = a.libraries.Disconnect(ctx, admin.User.ID, request.Id, clientFrom(ctx))
	if errors.Is(err, library.ErrLibraryNotFound) {
		return gen.AdminDeleteLibrary404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: libraryNotFound(ctx),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("disconnecting a library: %w", err)
	}

	return gen.AdminDeleteLibrary204Response{}, nil
}

// AdminReadLibrary asks for a reading of a library, which one that waits or runs already is as well. An unknown ID gets
// a 404 problem.
func (a *adminAPI) AdminReadLibrary(
	ctx context.Context,
	request gen.AdminReadLibraryRequestObject,
) (gen.AdminReadLibraryResponseObject, error) {
	if _, err := administratorFrom(ctx); err != nil {
		return nil, err
	}

	err := a.libraries.ReadNow(ctx, request.Id)
	if errors.Is(err, library.ErrLibraryNotFound) {
		return gen.AdminReadLibrary404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: libraryNotFound(ctx),
		}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("starting a reading: %w", err)
	}

	return gen.AdminReadLibrary204Response{}, nil
}

// adminLibraryOf describes a library as the contract does.
func adminLibraryOf(l library.Library) gen.AdminLibrary {
	return gen.AdminLibrary{
		Id: l.ID, OwnerId: l.OwnerID, Name: l.Name, Path: l.Path, State: gen.AdminLibraryState(l.State),
		LastReadAt: l.LastReadAt, Files: l.Files, UnreadableFiles: l.UnreadableFiles,
	}
}

// invalidLibrary is the problem for a field of a library that is refused, with the reason.
func invalidLibrary(ctx context.Context, field, message string) gen.Problem {
	return fieldProblem(ctx, http.StatusUnprocessableEntity, codeInvalidLibrary,
		"Some fields of the library are not valid.", []fieldError{{Field: field, Message: message}})
}

// invalidLibraryName is the problem for a name that no library can have.
func invalidLibraryName(ctx context.Context) gen.Problem {
	return invalidLibrary(ctx, "name", "Enter a name of 1 to 80 characters without control characters.")
}

// folderUnreadable is the problem for a folder that is there, but that the service cannot list.
func folderUnreadable(ctx context.Context) gen.Problem {
	return newProblem(ctx, http.StatusUnprocessableEntity, codeFolderUnreadable,
		"ToneSmith has no right to read this folder. Whoever runs this instance can give it that right.")
}

// libraryNotFound is the problem for an ID that names no library.
func libraryNotFound(ctx context.Context) gen.ProblemApplicationProblemPlusJSONResponse {
	return notFoundProblem(ctx, "No library has this ID.")
}
