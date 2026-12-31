package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// fieldError is a request field that breaks the contract, for the errors list of an invalid_request problem. Its
// message is shown to the client, so it never repeats the value, which may be a secret.
type fieldError struct {
	Field   string
	Message string
}

// invalidRequest returns the invalid_request problem listing errs, the request fields that break the contract.
func invalidRequest(ctx context.Context, errs []fieldError) gen.Problem {
	return fieldProblem(ctx, http.StatusBadRequest, codeInvalidRequest, "Some fields are not valid.", errs)
}

// fieldProblem returns the problem with the given status, code and detail that lists errs, the request fields at
// fault, each with a message that never repeats the value.
func fieldProblem(ctx context.Context, status int, code, detail string, errs []fieldError) gen.Problem {
	problem := newProblem(ctx, status, code, detail)

	items := make([]struct {
		Field   string `json:"field"`
		Message string `json:"message"`
	}, len(errs))
	for i, err := range errs {
		items[i].Field, items[i].Message = err.Field, err.Message
	}

	problem.Errors = &items

	return problem
}

// invalidTexts returns the 422 problem with the given code for invalid, which has what is wrong with each field at
// fault.
func invalidTexts(ctx context.Context, code string, invalid map[string]string) gen.Problem {
	errs := make([]fieldError, 0, len(invalid))
	for _, field := range slices.Sorted(maps.Keys(invalid)) {
		errs = append(errs, fieldError{Field: field, Message: invalid[field]})
	}

	return fieldProblem(ctx, http.StatusUnprocessableEntity, code, "Some fields are not valid.", errs)
}

// requestValidator holds every request to an operation to api/openapi.yaml before the generated server binds it:
// path and query parameters and the JSON body, with their required fields, types, formats and lengths. The
// generated binding checks types and some formats but not required fields or lengths, so without it a body such as
// {} would reach the operation with empty values. Security requirements are not checked here.
type requestValidator struct {
	router  routers.Router
	options *openapi3filter.Options
	logger  *slog.Logger
}

// contract is what a validator takes from the API document. It is only read once it is made, so validators share it.
type contract struct {
	router  routers.Router
	options *openapi3filter.Options
}

// sharedContract reads the API document compiled into the binary, the one the generated server was made from, once per
// process: that takes a noticeable time, and the document does not change.
//
//nolint:gochecknoglobals // One document per process is the point.
var sharedContract = sync.OnceValues(func() (*contract, error) {
	doc, err := gen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("loading the API document: %w", err)
	}

	return newContract(doc)
})

// newRequestValidator returns a validator for the API document that logs to logger.
func newRequestValidator(logger *slog.Logger) (*requestValidator, error) {
	shared, err := sharedContract()
	if err != nil {
		return nil, err
	}

	return &requestValidator{router: shared.router, options: shared.options, logger: logger}, nil
}

// emailFormat is [openapi3.FormatOfStringForEmail] without the two letters outside ASCII that become ASCII ones when
// they are lowered, the Kelvin sign (k) and the capital I with a dot (i): an address with one looks like another and
// would be taken for it, which could be an administrator's.
const emailFormat = `^[^@\x{212A}\x{0130}]+@[^@<>",\s\x{212A}\x{0130}]+$`

// newContract prepares doc, an API document, for the validators.
func newContract(doc *openapi3.T) (*contract, error) {
	// The document's only server is the relative "/"; without servers, routes match by path alone.
	doc.Servers = nil

	// Formats beyond date and date-time are opt-in. They are set on this document, not process-wide.
	doc.SetStringFormatValidator("email", openapi3.NewRegexpFormatValidator(emailFormat))
	doc.SetStringFormatValidator("uuid",
		openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForUUIDOfRFC9562))

	router, err := legacy.NewRouter(doc)
	if err != nil {
		return nil, fmt.Errorf("routing the API document: %w", err)
	}

	return &contract{
		router: router,
		options: &openapi3filter.Options{
			// Validation stops at the first error: a body of 1 MiB can break the document hundreds of thousands of
			// times,
			// and collecting every error takes hundreds of megabytes, before anybody has signed in.
			MultiError:              false,
			SkipSettingDefaults:     true,
			KeepValidatedValue:      true,
			AuthenticationFunc:      openapi3filter.NoopAuthenticationFunc,
			SchemaValidationOptions: doc.GetSchemaValidationOptions(),
		},
	}, nil
}

// middleware is the [gen.MiddlewareFunc] that refuses a request breaking the document with a 400 invalid_request
// problem naming the first field at fault, or a 413 problem when its body is over the size limit. It runs after the
// mux has routed the request and before the body is bound, and it works on the request itself, so the body it reads
// is put back for the operation and the route pattern stays visible to the metrics.
//
// The operation must see exactly the value that was checked. encoding/json, which the generated binding falls back
// to, matches member names ignoring case and lets a later member win, so {"password":"ok","Password":"<too long>"}
// would be checked on one value and bound with the other. Two things close that gap for every operation: the body is
// kept as the validated value, which the binding uses as it is (KeepValidatedValue), and every object of a request
// body says additionalProperties: false in the document, so a member that is not documented, "Password" next to
// "password" included, is refused before any decoder can read it.
func (v *requestValidator) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, pathParams, err := v.router.FindRoute(r)
		if err != nil && strings.Contains(strings.ToUpper(r.URL.EscapedPath()), "%2F") {
			// The mux takes an encoded slash for a part of a parameter and the document's router for a separator: such
			// a path names nothing here, and anybody can ask for one, so it is not logged.
			writeProblem(w, r, http.StatusNotFound, codeNotFound, "")

			return
		}

		if err != nil && r.Method == http.MethodHead {
			// The mux takes HEAD for GET, and the document has no HEAD operation. Running the GET without its body
			// would not do: some change things, such as the steps of a sign-in at an identity provider.
			w.Header().Set("Allow", v.methodsOf(r))
			writeProblem(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "")

			return
		}

		if err != nil {
			// The mux routed any other request to an operation of the same document, so this cannot happen; failing
			// closed keeps an unchecked request from ever reaching an operation.
			v.logger.ErrorContext(
				r.Context(),
				"request validation found no operation",
				slog.String("error", err.Error()),
			)
			writeProblem(w, r, http.StatusInternalServerError, codeInternalError, "")

			return
		}

		checked, options := r, v.options

		if maxFileOf(r.Pattern, MaxFileBytes) > 0 {
			// Checking a body reads all of it into memory, and so does checking the security requirements of an
			// operation, whatever the options say. A file has no schema, and the operation checks it: the check gets
			// the request without it.
			withoutBody := *v.options
			withoutBody.ExcludeRequestBody = true
			checked, options = r.Clone(r.Context()), &withoutBody
			checked.Body = http.NoBody
		}

		err = openapi3filter.ValidateRequest(r.Context(), &openapi3filter.RequestValidationInput{
			Request: checked, PathParams: pathParams, Route: route, Options: options,
		})
		if err != nil {
			refuseInvalidRequest(w, r, err)

			return
		}

		next.ServeHTTP(w, r)
	})
}

// methodsOf returns the methods of the document's path that r names, in order, for the Allow header of a HEAD that
// is refused. The mux took r for a GET, so the path has one.
func (v *requestValidator) methodsOf(r *http.Request) string {
	get := r.Clone(r.Context())
	get.Method = http.MethodGet

	route, _, err := v.router.FindRoute(get)
	if err != nil {
		return http.MethodGet
	}

	return strings.Join(slices.Sorted(maps.Keys(route.PathItem.Operations())), ", ")
}

// refuseInvalidRequest answers a request that err, a validation error, says breaks the document. The error itself
// is neither logged nor sent: its text quotes the submitted values, which may be passwords.
func refuseInvalidRequest(w http.ResponseWriter, r *http.Request, err error) {
	if maxBytes := new(http.MaxBytesError); errors.As(err, &maxBytes) {
		writeProblem(w, r, http.StatusRequestEntityTooLarge, codeRequestTooLarge, "")

		return
	}

	fields := collectFieldErrors(err, nil)
	if len(fields) == 0 {
		writeProblem(w, r, http.StatusBadRequest, codeInvalidRequest, "The request is malformed.")

		return
	}

	sendProblem(w, invalidRequest(r.Context(), fields))
}

// collectFieldErrors appends to out an error for each request field that err, a validation error, names.
// Failures that name no field, such as a body that is not JSON, add nothing.
func collectFieldErrors(err error, out []fieldError) []fieldError {
	// The tree is walked by hand: errors.As would stop at the first error of a MultiError.
	switch e := err.(type) { //nolint:errorlint // Wrapped errors are unwrapped below.
	case openapi3.MultiError:
		for _, inner := range e {
			out = collectFieldErrors(inner, out)
		}

		return out
	case *openapi3filter.RequestError:
		if e.Parameter != nil {
			return append(out, fieldError{Field: e.Parameter.Name, Message: parameterMessage(e.Err)})
		}

		if e.Err == nil {
			return out
		}

		return collectFieldErrors(e.Err, out)
	case *openapi3.SchemaError:
		return appendSchemaError(e, out)
	}

	if inner := errors.Unwrap(err); inner != nil {
		return collectFieldErrors(inner, out)
	}

	return out
}

// appendSchemaError appends the field error of a body schema failure. A failure of an allOf is reported through
// the failures of its parts, which name the fields.
func appendSchemaError(err *openapi3.SchemaError, out []fieldError) []fieldError {
	if err.SchemaField == "allOf" && err.Origin != nil {
		if parts := collectFieldErrors(err.Origin, nil); len(parts) > 0 {
			return append(out, parts...)
		}
	}

	field := strings.Join(err.JSONPointer(), ".")
	if field == "" {
		return out // the body as a whole, such as an array where an object belongs: reported as malformed
	}

	return append(out, fieldError{Field: field, Message: schemaMessage(err)})
}

// parameterMessage describes the failure err of a path or query parameter.
func parameterMessage(err error) string {
	if errors.Is(err, openapi3filter.ErrInvalidRequired) {
		return messageRequired
	}

	if schemaErr, ok := errors.AsType[*openapi3.SchemaError](err); ok {
		return schemaMessage(schemaErr)
	}

	return messageNotValid
}

// Messages of field errors that several rules share.
const (
	messageNotValid   = "This value is not valid."
	messageWrongType  = "This value has the wrong type."
	messageBadFormat  = "This value does not have the expected format."
	messageOutOfRange = "This number is out of range."
	messageRequired   = "This field is required."
)

// schemaMessages describe the rules of a schema whose message does not depend on the schema, by schema field.
//
//nolint:gochecknoglobals // A read-only lookup table.
var schemaMessages = map[string]string{
	"required":         messageRequired,
	"type":             messageWrongType,
	"nullable":         messageWrongType,
	"pattern":          messageBadFormat,
	"enum":             "Use one of the allowed values.",
	"minimum":          messageOutOfRange,
	"maximum":          messageOutOfRange,
	"exclusiveMinimum": messageOutOfRange,
	"exclusiveMaximum": messageOutOfRange,
}

// schemaMessage describes which rule of the schema a value broke, without the value.
func schemaMessage(err *openapi3.SchemaError) string {
	if message, ok := schemaMessages[err.SchemaField]; ok {
		return message
	}

	schema := err.Schema
	if schema == nil {
		return messageNotValid
	}

	if isMissing(err.SchemaField, schema) {
		return messageRequired
	}

	switch err.SchemaField {
	case "maxLength":
		if schema.MaxLength != nil {
			return fmt.Sprintf("Use at most %d characters.", *schema.MaxLength)
		}
	case "maxItems":
		return maxItemsMessage(schema)
	case "minLength":
		return fmt.Sprintf("Use at least %d characters.", schema.MinLength)
	case "format":
		if schema.Format == "email" {
			return "Enter an email address."
		}

		return messageBadFormat
	}

	return messageNotValid
}

// isMissing reports whether a value that broke field, a rule of the schema, is empty where one character or one entry
// is the least. That is a missing value.
func isMissing(field string, schema *openapi3.Schema) bool {
	return field == "minLength" && schema.MinLength == 1 || field == "minItems" && schema.MinItems == 1
}

// maxItemsMessage describes the limit of a list, as a message about a string names its length. It never repeats the
// entries.
func maxItemsMessage(schema *openapi3.Schema) string {
	switch {
	case schema.MaxItems == nil:
		return messageNotValid
	case *schema.MaxItems == 1:
		return "Use at most 1 item."
	default:
		return fmt.Sprintf("Use at most %d items.", *schema.MaxItems)
	}
}
