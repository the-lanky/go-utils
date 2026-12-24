package gostorage

import (
	"errors"
	"testing"
)

type sdkError struct{ code string }

func (e *sdkError) Error() string { return e.code }

func TestNotFoundKeepsBothErrors(t *testing.T) {
	cause := &sdkError{code: "NoSuchKey"}
	err := NotFound(cause)
	if !errors.Is(err, ErrNotFound) {
		t.Fatal("want errors.Is(err, ErrNotFound)")
	}
	var got *sdkError
	if !errors.As(err, &got) || got != cause {
		t.Fatal("want the SDK error reachable with errors.As")
	}
	if err.Error() != "gostorage: object not found: NoSuchKey" {
		t.Fatalf("Error() = %q", err.Error())
	}
}
