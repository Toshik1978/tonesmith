package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"uuid"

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
		response[i] = gen.LibraryFolder{Name: folder.Name, Path: folder.Path, Calibre: folder.Calibre}
	}

	return response, nil
}

// AdminListLibraryTags lists the tags of the Calibre library in a folder that can be connected, or that is connected as
// one. Any other path gets a 404 problem, and a Calibre library that cannot be read a 422 calibre_unreadable one.
func (a *adminAPI) AdminListLibraryTags(
	ctx context.Context,
	request gen.AdminListLibraryTagsRequestObject,
) (gen.AdminListLibraryTagsResponseObject, error) {
	if _, err := administratorFrom(ctx); err != nil {
		return nil, err
	}

	tags, err := a.libraries.Tags(ctx, request.Params.Path)

	switch {
	case errors.Is(err, library.ErrFolderNotFound):
		return gen.AdminListLibraryTags404ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: notFoundProblem(ctx, folderNotFound),
		}, nil
	case errors.Is(err, library.ErrFolderUnreadable):
		return gen.AdminListLibraryTags422ApplicationProblemPlusJSONResponse(folderUnreadable(ctx)), nil
	case errors.Is(err, library.ErrCalibreUnreadable):
		return gen.AdminListLibraryTags422ApplicationProblemPlusJSONResponse(calibreUnreadable(ctx)), nil
	case err != nil:
		return nil, fmt.Errorf("listing the tags: %w", err)
	}

	response := make(gen.AdminListLibraryTags200JSONResponse, len(tags))
	for i, tag := range tags {
		response[i] = gen.LibraryTag{Name: tag.Name, Books: tag.Books}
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

// AdminCreateLibrary connects a folder as the library of a user or of everyone. Sharing it without the confirmation
// gets a 400 sharing_unconfirmed problem. A field that is refused gets a 422 invalid_library problem, a folder that the
// service cannot list a 422 folder_unreadable one, and one that is, or is inside or around, a connected one a 409
// folder_taken one.
func (a *adminAPI) AdminCreateLibrary(
	ctx context.Context,
	request gen.AdminCreateLibraryRequestObject,
) (gen.AdminCreateLibraryResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	input := library.ConnectInput{
		Name: request.Body.Name, Path: request.Body.Path,
		ConfirmRight: isConfirmed(request.Body.ConfirmRightToShare),
	}
	if request.Body.Tag != nil {
		input.Tag = *request.Body.Tag
	}

	if request.Body.OwnerId != nil {
		input.OwnerID = *request.Body.OwnerId
	}

	connected, err := a.libraries.Connect(ctx, admin.User.ID, input, clientFrom(ctx))

	if problem := unprocessableLibrary(ctx, err); problem != nil {
		return gen.AdminCreateLibrary422ApplicationProblemPlusJSONResponse(*problem), nil
	}

	switch {
	case errors.Is(err, library.ErrSharingUnconfirmed):
		return gen.AdminCreateLibrary400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: sharingUnconfirmed(ctx),
		}, nil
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

// AdminUpdateLibrary gives a library another name, tag or audience, or says whether files may be added to it. Sharing
// it without the confirmation gets a 400 sharing_unconfirmed problem, the audience of the library of another user a 403
// library_of_other_user one, a library to which no files can be added a 409 library_not_eligible or
// library_not_writable one, and an unknown ID a 404 one.
func (a *adminAPI) AdminUpdateLibrary(
	ctx context.Context,
	request gen.AdminUpdateLibraryRequestObject,
) (gen.AdminUpdateLibraryResponseObject, error) {
	admin, err := administratorFrom(ctx)
	if err != nil {
		return nil, err
	}

	change, err := libraryChangeOf(request.Body)
	if err != nil {
		return nil, err
	}

	err = a.libraries.Change(ctx, admin.User.ID, request.Id, change, clientFrom(ctx))

	if problem := unprocessableLibrary(ctx, err); problem != nil {
		return gen.AdminUpdateLibrary422ApplicationProblemPlusJSONResponse(*problem), nil
	}

	if code, detail := addingRefused(err); code != "" {
		return gen.AdminUpdateLibrary409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: conflict(ctx, code, detail),
		}, nil
	}

	switch {
	case errors.Is(err, library.ErrSharingUnconfirmed):
		return gen.AdminUpdateLibrary400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: sharingUnconfirmed(ctx),
		}, nil
	case errors.Is(err, library.ErrLibraryOfOther):
		return gen.AdminUpdateLibrary403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: gen.ForbiddenApplicationProblemPlusJSONResponse(
				newProblem(ctx, http.StatusForbidden, codeLibraryOfOtherUser,
					"This library belongs to another user, so you cannot change who sees it. You can disconnect it."),
			),
		}, nil
	case errors.Is(err, library.ErrLibraryNotFound):
		return gen.AdminUpdateLibrary404ApplicationProblemPlusJSONResponse(libraryNotFound(ctx)), nil
	case err != nil:
		return nil, fmt.Errorf("changing a library: %w", err)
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
	described := gen.AdminLibrary{
		Id: l.ID, Name: l.Name, Path: l.Path, State: gen.AdminLibraryState(l.State), SharedAt: l.SharedAt,
		AcceptsFiles: l.AcceptsFiles, LastReadAt: l.LastReadAt, Files: l.Files, UnreadableFiles: l.UnreadableFiles,
	}

	if l.Kind == library.KindCalibre {
		described.Tag = &l.Tag
	}

	if l.OwnerID != uuid.Nil() {
		described.OwnerId = &l.OwnerID
	}

	if l.SharedBy != uuid.Nil() {
		described.SharedBy = &l.SharedBy
	}

	return described
}

// isConfirmed reports whether a request says that the administrator has the right to share a library.
func isConfirmed(given *bool) bool { return given != nil && *given }

// sharingUnconfirmed is the problem for sharing a library without saying that one has the right to.
func sharingUnconfirmed(ctx context.Context) gen.ProblemApplicationProblemPlusJSONResponse {
	return gen.ProblemApplicationProblemPlusJSONResponse(newProblem(ctx, http.StatusBadRequest, codeSharingUnconfirmed,
		"Confirm that you have the right to share everything in this library."))
}

// libraryChangeOf returns what body asks to change. An owner of null is everyone.
func libraryChangeOf(body *gen.LibraryUpdate) (library.ChangeInput, error) {
	change := library.ChangeInput{
		Name: body.Name, Tag: body.Tag, ConfirmRight: isConfirmed(body.ConfirmRightToShare),
		AcceptsFiles: body.AcceptsFiles,
	}

	if body.OwnerId != nil {
		// Null leaves the ID of no user, which is the domain's word for everyone. The contract was checked before.
		change.OwnerID = new(uuid.UUID)
		if err := json.Unmarshal(body.OwnerId, change.OwnerID); err != nil {
			return library.ChangeInput{}, fmt.Errorf("decoding the owner of a library: %w", err)
		}
	}

	return change, nil
}

// unprocessableLibrary returns the problem for err when it refuses a field of a library or its folder, and else nil.
func unprocessableLibrary(ctx context.Context, err error) *gen.Problem {
	var problem gen.Problem

	switch {
	case errors.Is(err, library.ErrInvalidName):
		problem = invalidLibraryName(ctx)
	case errors.Is(err, library.ErrOwnerNotFound):
		problem = invalidLibrary(ctx, "owner_id", "This user has no account.")
	case errors.Is(err, library.ErrFolderNotFound):
		problem = invalidLibrary(ctx, "path", folderNotFound)
	case errors.Is(err, library.ErrFolderUnreadable):
		problem = folderUnreadable(ctx)
	case errors.Is(err, library.ErrInvalidTag):
		problem = invalidLibrary(ctx, "tag",
			"Choose a tag that a book in this Calibre library has. A folder without one takes no tag.")
	case errors.Is(err, library.ErrCalibreUnreadable):
		problem = calibreUnreadable(ctx)
	default:
		return nil
	}

	return &problem
}

// addingRefused returns the code and the detail of the problem for err when it says that no files can be added to a
// library, and else nothing.
func addingRefused(err error) (code, detail string) {
	switch {
	case errors.Is(err, library.ErrLibraryNotEligible):
		return codeLibraryNotEligible, "Files can be added only to a folder of one user that is not a Calibre library."
	case errors.Is(err, library.ErrLibraryNotWritable):
		return codeLibraryNotWritable, "ToneSmith cannot make a file in this folder. Whoever runs this instance can " +
			"check that the folder can be reached, that its disk is not full, and that ToneSmith has the right to " +
			"write to it."
	case errors.Is(err, library.ErrNoHardLinks):
		return codeLibraryNotWritable, "The file system of this folder has no hard links, which ToneSmith needs to " +
			"add files safely. Whoever runs this instance can move the folder to one that has them, such as ext4."
	default:
		return "", ""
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

// calibreUnreadable is the problem for a folder without a Calibre library that can be read now.
func calibreUnreadable(ctx context.Context) gen.Problem {
	return newProblem(
		ctx,
		http.StatusUnprocessableEntity,
		codeCalibreUnreadable,
		"The Calibre library cannot be read. Close Calibre and try again. If that does not help, open the library "+
			"once in Calibre and close it.",
	)
}

// libraryNotFound is the problem for an ID that names no library.
func libraryNotFound(ctx context.Context) gen.ProblemApplicationProblemPlusJSONResponse {
	return notFoundProblem(ctx, "No library has this ID.")
}
