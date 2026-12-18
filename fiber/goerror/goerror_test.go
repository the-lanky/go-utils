package goerror

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const errNotFound GoFiberErrorCode = 404001

func register() {
	RegisterGoFiberError(
		map[GoFiberErrorCode]*GoFiberErrorCommon{
			errNotFound: {ClientMessage: "Data not found", ErrorCode: errNotFound},
		},
		map[GoFiberErrorCode]int{errNotFound: http.StatusNotFound},
	)
}

func TestComposeRegisteredCode(t *testing.T) {
	register()
	e := ComposeClientError(errNotFound, errors.New("record not found"))
	if e.ClientMessage != "Data not found" || e.GetStatusCode() != http.StatusNotFound {
		t.Fatalf("got %+v status %d", e, e.GetStatusCode())
	}
	if e.ErrorMessage == nil || *e.ErrorMessage != "record not found" {
		t.Fatalf("ErrorMessage = %v", e.ErrorMessage)
	}
	if h := e.ToGoFiberErrorHttp(); h.StatusName != "Not Found" {
		t.Fatalf("StatusName = %q", h.StatusName)
	}
}

func TestComposeDoesNotNestExistingError(t *testing.T) {
	register()
	first := ComposeClientError(errNotFound, errors.New("record not found"))
	second := ComposeClientError(errNotFound, first)
	third := ComposeClientError(errNotFound, fmt.Errorf("repo: %w", second))

	for _, e := range []*GoFiberErrorCommon{second, third} {
		if e != first {
			t.Fatalf("expected the original error back, got %+v", e)
		}
		if *e.ErrorMessage != "record not found" {
			t.Fatalf("ErrorMessage nested: %q", *e.ErrorMessage)
		}
		if strings.Contains(*e.ErrorStack, "Trace:") {
			t.Fatalf("ErrorStack nested: %q", *e.ErrorStack)
		}
	}
}

func TestComposeUnknownCode(t *testing.T) {
	register()
	e := ComposeClientError(GoFiberErrorCode(999), errors.New("boom"))
	if e.ClientMessage != "Unknown error" || e.GetStatusCode() != http.StatusInternalServerError {
		t.Fatalf("got %+v status %d", e, e.GetStatusCode())
	}
}

func TestRequestErrorDefaultsAfterRegistration(t *testing.T) {
	register()
	for code, status := range map[GoFiberErrorCode]int{
		BAD_REQUEST:      http.StatusBadRequest,
		VALIDATION_ERROR: http.StatusUnprocessableEntity,
	} {
		e := ComposeClientError(code, errors.New("invalid input"))
		if e.ErrorCode != code || e.GetStatusCode() != status || e.ServerMessage != nil || e.ClientMessage == "Unknown error" {
			t.Errorf("code %d produced %+v with status %d", code, e, e.GetStatusCode())
		}
	}
}
