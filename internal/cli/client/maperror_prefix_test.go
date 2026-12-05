package client

import (
	"errors"
	"testing"

	"connectrpc.com/connect"
)

func TestMapErrorDropsRepeatedCodePrefixes(t *testing.T) {
	inner := connect.NewError(connect.CodeNotFound, errors.New("object not found"))
	wrapped := connect.NewError(connect.CodeNotFound, inner)
	if got := MapError(wrapped).Error(); got != "not found: object not found" {
		t.Fatalf("MapError = %q", got)
	}
	twice := connect.NewError(connect.CodeAlreadyExists, connect.NewError(connect.CodeAlreadyExists, errors.New("already_exists: slug already in use")))
	if got := MapError(twice).Error(); got != "already exists: slug already in use" {
		t.Fatalf("MapError = %q", got)
	}
	plain := connect.NewError(connect.CodeInvalidArgument, errors.New("name: must not be empty"))
	if got := MapError(plain).Error(); got != "invalid argument: name: must not be empty" {
		t.Fatalf("MapError changed an ordinary message: %q", got)
	}
}
