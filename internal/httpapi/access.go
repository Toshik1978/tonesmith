package httpapi

import "errors"

// access is who may call an operation.
type access int

const (
	// accessUnclassified is the zero value of access. It is refused rather than served, so that an operation whose
	// class was never set is not public by accident.
	accessUnclassified access = iota
	// accessPublic operations are served to anyone, without looking at a session.
	accessPublic
	// accessAnyone operations are served to anyone, and act for the signed-in user when the request has a session.
	accessAnyone
	// accessUser operations act for a signed-in user, on that user's own data only.
	accessUser
	// accessAdmin operations act for a signed-in administrator.
	accessAdmin
)

// errUnclassifiedOperation is returned for an operation that operationAccess does not classify. It becomes a 500
// problem.
var errUnclassifiedOperation = errors.New("operation has no access classification")

// operationAccess classifies every operation of api/openapi.yaml by its generated name. An operation added to the
// document must be added here before it is served at all; a test holds this table to the document both ways.
//
//nolint:gochecknoglobals // A lookup table that only tests change.
var operationAccess = map[string]access{
	"GetLiveness":  accessPublic,
	"GetReadiness": accessPublic,
	"GetVersion":   accessPublic,

	// Signing in, and the one-time link that creates an account.
	"GetSignInOptions": accessPublic,
	"InspectLink":      accessPublic,
	// Whatever session the browser has, a sign-in ends it for the new one, so these need to see it; they take the
	// expected user, which is compared with that session.
	"SignIn":              accessAnyone,
	operationFinishSignIn: accessAnyone,
	"StartPasskeySignIn":  accessAnyone,
	"FinishPasskeySignIn": accessAnyone,
	// A signed-in browser gets a 409, so this one needs to see the session.
	"CompleteLink": accessAnyone,
	"SignOut":      accessUser,

	// The signed-in user's own account.
	"GetMe":            accessUser,
	"UpdateMe":         accessUser,
	"ChangePassword":   accessUser,
	"ListMySessions":   accessUser,
	"EndAllMySessions": accessUser,
	"ListMySettings":   accessUser,
	"PutMySetting":     accessUser,
	"DeleteMySetting":  accessUser,
	"ExportMyData":     accessUser,
	"DeleteMyAccount":  accessUser,

	// The signed-in user's authenticator app and recovery codes.
	"GetMySecurity":        accessUser,
	"StartAuthenticator":   accessUser,
	"ConfirmAuthenticator": accessUser,
	"RemoveAuthenticator":  accessUser,
	"RenewRecoveryCodes":   accessUser,

	// The signed-in user's passkeys, and the removal of the password in favour of another way to sign in.
	"StartPasskey":   accessUser,
	"AddPasskey":     accessUser,
	"RenamePasskey":  accessUser,
	"RemovePasskey":  accessUser,
	"RemovePassword": accessUser,

	// Signing in at an identity provider. The start and the callback are a browser's navigations, which act for the
	// signed-in user when there is one: a link needs that session, a sign-in and an invite are refused with it.
	"ListSignInProviders": accessPublic,
	"StartOidc":           accessAnyone,
	"OidcCallback":        accessAnyone,
	// The signed-in user's linked identities.
	"ListMyIdentities": accessUser,
	"UnlinkIdentity":   accessUser,

	// Users, invites, reset links, identity providers, instance settings and password sign-in.
	"AdminListUsers":       accessAdmin,
	"AdminDeleteUser":      accessAdmin,
	"AdminSetUserStatus":   accessAdmin,
	"AdminIssueResetLink":  accessAdmin,
	"AdminRevokeResetLink": accessAdmin,
	"AdminEndUserSessions": accessAdmin,
	// An authenticator app that its owner has lost.
	"AdminRemoveAuthenticator": accessAdmin,
	"AdminCreateInvite":        accessAdmin,
	"AdminRevokeInvite":        accessAdmin,
	"AdminListSecurityEvents":  accessAdmin,
	"AdminListProviders":       accessAdmin,
	"AdminCreateProvider":      accessAdmin,
	"AdminPutProvider":         accessAdmin,
	"AdminDeleteProvider":      accessAdmin,
	"AdminListSettings":        accessAdmin,
	"AdminPutSettings":         accessAdmin,
	"AdminPutSetting":          accessAdmin,
	"AdminDeleteSetting":       accessAdmin,
	"AdminGetPasswordSignIn":   accessAdmin,

	// What the signed-in user finds in their own libraries and in the shared ones, and the paper books that they add.
	// The entry service lets only an administrator change a shared entry.
	"ListLibraryEntries": accessUser,
	"CreateLibraryEntry": accessUser,
	"GetLibraryEntry":    accessUser,
	"UpdateLibraryEntry": accessUser,
	"DeleteLibraryEntry": accessUser,
	// What waits to be sorted, and what was decided. The placement service lets only an administrator decide about a
	// shared library.
	"ListLibraryUnsorted":    accessUser,
	"ListLibraryPlacements":  accessUser,
	"PutLibraryPlacement":    accessUser,
	"DeleteLibraryPlacement": accessUser,
	"PreviewLibrarySongs":    accessUser,
	"ListLibraryFolder":      accessUser,
	// The files of these libraries.
	"GetLibraryFileContent": accessUser,
	"GetLibraryEntryCover":  accessUser,

	// The songs of the signed-in user, which nobody else sees, administrators included.
	"ListSongs":        accessUser,
	"ListRecentSongs":  accessUser,
	"CreateSong":       accessUser,
	"GetSong":          accessUser,
	"UpdateSong":       accessUser,
	"DeleteSong":       accessUser,
	"PutSongEntry":     accessUser,
	"DeleteSongEntry":  accessUser,
	"CreateSongLink":   accessUser,
	"StartSongUpload":  accessUser,
	"GetSongUpload":    accessUser,
	operationSendPart:  accessUser,
	"StopSongUpload":   accessUser,
	operationFileFacts: accessUser,
	"UpdateSongLink":   accessUser,
	"DeleteSongLink":   accessUser,
	// Where the signed-in user searches, a list of their own.
	"GetMySearchSites": accessUser,
	"PutMySearchSites": accessUser,

	// The libraries of all users, and the folders that can become one.
	"AdminListLibraryFolders": accessAdmin,
	"AdminListLibraryTags":    accessAdmin,
	"AdminListLibraries":      accessAdmin,
	"AdminCreateLibrary":      accessAdmin,
	"AdminUpdateLibrary":      accessAdmin,
	"AdminDeleteLibrary":      accessAdmin,
	"AdminReadLibrary":        accessAdmin,
}
