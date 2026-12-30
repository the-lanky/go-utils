package goerror

import "github.com/gofiber/fiber/v3"

// UNKNOWN_ERROR is a constant that represents the unknown error code.
// It is used to represent the unknown error code.
var UNKNOWN_ERROR GoFiberErrorCode = 0

const (
	// BAD_REQUEST indicates that the request could not be parsed.
	BAD_REQUEST GoFiberErrorCode = 400
	// VALIDATION_ERROR indicates that a parsed request failed validation.
	VALIDATION_ERROR GoFiberErrorCode = 422
)

// unknownErrorMessage is what clients see for UNKNOWN_ERROR.
const unknownErrorMessage = "An unknown error occurred"

// GoFiberErrorDictionary is a struct that represents the error dictionary for the GoFiberErrorCommon.
// It is used to represent the error dictionary for the GoFiberErrorCommon.
type GoFiberErrorDictionary struct {
	errorCodes map[GoFiberErrorCode]*GoFiberErrorCommon
	httpCodes  map[GoFiberErrorCode]int
}

// errDict is a variable that represents the error dictionary for the GoFiberErrorCommon.
// It is used to represent the error dictionary for the GoFiberErrorCommon.
var errDict *GoFiberErrorDictionary = &GoFiberErrorDictionary{
	errorCodes: make(map[GoFiberErrorCode]*GoFiberErrorCommon),
	httpCodes:  make(map[GoFiberErrorCode]int),
}

// defaultRequestErrors answers for the built-in codes that errDict doesn't
// have, also when RegisterGoFiberError was never called.
var defaultRequestErrors = GoFiberErrorDictionary{
	errorCodes: map[GoFiberErrorCode]*GoFiberErrorCommon{
		UNKNOWN_ERROR:    {ClientMessage: unknownErrorMessage, ErrorCode: UNKNOWN_ERROR},
		BAD_REQUEST:      {ClientMessage: "Bad request", ErrorCode: BAD_REQUEST},
		VALIDATION_ERROR: {ClientMessage: "Validation failed", ErrorCode: VALIDATION_ERROR},
	},
	httpCodes: map[GoFiberErrorCode]int{
		UNKNOWN_ERROR:    fiber.StatusInternalServerError,
		BAD_REQUEST:      fiber.StatusBadRequest,
		VALIDATION_ERROR: fiber.StatusUnprocessableEntity,
	},
}

// RegisterGoFiberError is a function that registers the error dictionary for the GoFiberErrorCommon.
// It takes a map of GoFiberErrorCode and a map of GoFiberErrorCode and returns nothing.
// Request error codes keep their defaults unless explicitly overridden.
// This is used to register the error dictionary for the GoFiberErrorCommon.
func RegisterGoFiberError(
	errCodes map[GoFiberErrorCode]*GoFiberErrorCommon,
	httpCodes map[GoFiberErrorCode]int,
) {
	errDict = &GoFiberErrorDictionary{
		errorCodes: errCodes,
		httpCodes:  httpCodes,
	}

	errDict.errorCodes[UNKNOWN_ERROR] = &GoFiberErrorCommon{
		ClientMessage: unknownErrorMessage,
		ServerMessage: nil,
		ErrorCode:     UNKNOWN_ERROR,
	}

	errDict.httpCodes[UNKNOWN_ERROR] = fiber.StatusInternalServerError
}
