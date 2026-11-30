package main

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJoinErrorsPreservesBothCauses(t *testing.T) {
	readErr := errors.New("read close")
	rawErr := errors.New("raw close")
	joined := joinErrors(readErr, rawErr)
	require.ErrorIs(t, joined, readErr)
	require.ErrorIs(t, joined, rawErr)
	require.NoError(t, joinErrors(nil, nil))
	require.ErrorIs(t, joinErrors(nil, rawErr), rawErr)
}
